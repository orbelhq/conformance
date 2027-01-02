package checks

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"slices"
	"time"

	"github.com/orbelhq/conformance/program"
)

// lookingPace is the time between two looks at the logs.
const lookingPace = 500 * time.Millisecond

// sendsTheWholeFile makes pauses that are shorter than the longest silence, and longer than it together.
func sendsTheWholeFile(ctx context.Context, sent download) error {
	const (
		parts = 4
		pause = longestSilence * 2 / 5
	)

	for part := range parts {
		if part > 0 {
			time.Sleep(pause)
		}

		if err := sent.receives(part, parts); err != nil {
			return err
		}
	}

	return sent.endsInLogs(ctx, nil)
}

// receives checks the next part of the file, when it is cut in this number of parts.
func (d download) receives(part, parts int) error {
	size := largestFile / parts

	received, err := d.Next(size)
	if err != nil {
		return fmt.Errorf("the answer is cut in the part %d of %d: %w", part+1, parts, err)
	}

	if received != d.file.content[part*size:(part+1)*size] {
		return fmt.Errorf("the part %d of %d is not the one of the file", part+1, parts)
	}

	return nil
}

func cutsWhoReadsNothing(ctx context.Context, sent download) error {
	return sent.isCut(ctx, expectedCut{after: longestSilence, reason: callerIsSlow}, func() error { return nil })
}

func cutsWhoSendsEmptyLines(ctx context.Context, sent download) error {
	return sent.isCut(ctx, expectedCut{after: longestSilence, reason: callerIsSlow}, sent.SendEmptyLine)
}

func cutsWhoReadsTooSlowly(ctx context.Context, sent download) error {
	return sent.isCut(ctx, expectedCut{after: longestSending, reason: callerIsSlow}, sent.readSlowly)
}

// endsTheAnswerBeforeItStops makes a pause that is shorter than the time that a server has to end its requests.
func endsTheAnswerBeforeItStops(ctx context.Context, sent download) error {
	err := errors.Join(sent.receives(0, 2), sent.server.AskToStop())

	time.Sleep(endTime * 2 / 5)

	return errors.Join(err, sent.receives(1, 2), sent.endsInLogs(ctx, nil))
}

func cutsTheAnswerWhenItStops(ctx context.Context, sent download) error {
	return sent.isCutByStop(ctx, expectedCut{after: endTime, reason: serverStops})
}

// cutsTheAnswerAfterABlockedWrite gives 30 seconds more to a write that PHP cannot interrupt once it is blocked.
func cutsTheAnswerAfterABlockedWrite(ctx context.Context, sent download) error {
	return sent.isCutByStop(ctx, expectedCut{after: endTime, blockedWrite: longestSilence, reason: serverStops})
}

func (d download) isCutByStop(ctx context.Context, expected expectedCut) error {
	if err := d.server.AskToStop(); err != nil {
		return err
	}

	return d.isCut(ctx, expected, d.readSlowly)
}

// readSlowly reads a piece at each look: the whole file needs more than the longest sending.
func (d download) readSlowly() error {
	const piece = largestFile * 3 / 4 / int(longestSending/lookingPace)

	_, err := d.Next(piece)

	return err
}

func writesThatTheCallerLeft(ctx context.Context, sent download) error {
	_, err := sent.Next(megabyte)

	return errors.Join(err, sent.Leave(), sent.endsInLogs(ctx, callerLeft))
}

// expectedCut is the time after which the server cuts an answer, and the word that it writes.
type expectedCut struct {
	after time.Duration
	// blockedWrite is how much later the cut may come, when a write must end first.
	blockedWrite time.Duration
	reason       string
}

// isCut checks when the server leaves, what it writes, and that the connection is over.
func (d download) isCut(ctx context.Context, expected expectedCut, doMeanwhile func() error) error {
	waited, err := d.waitForEnd(expected.after+expected.blockedWrite+toleratedDelay, doMeanwhile)
	if err != nil {
		return err
	}

	if waited < expected.after-time.Second {
		return fmt.Errorf("the server left after %s, expected %s", waited, expected.after)
	}

	return errors.Join(d.endsInLogs(ctx, expected.reason), d.isIncomplete())
}

// waitForEnd looks for the end of the request in the logs, and says how long it took. Until the server leaves, the
// caller does something at each look.
func (d download) waitForEnd(longest time.Duration, doMeanwhile func() error) (time.Duration, error) {
	opened, isOpen := time.Now(), true

	for time.Since(opened) < longest {
		if isLogged, err := d.isLogged(); isLogged || err != nil {
			return time.Since(opened), err
		}

		// An error says that the server left: its line comes.
		isOpen = isOpen && doMeanwhile() == nil

		time.Sleep(lookingPace)
	}

	return 0, fmt.Errorf("the request is not over in the logs after %s", longest)
}

// isIncomplete reads what is still on its way, until the end of the connection.
func (d download) isIncomplete() error {
	err := d.SkipRest()

	var failure net.Error
	if errors.As(err, &failure) && failure.Timeout() {
		return errors.New("the connection is still open after the end of the request")
	}

	if d.Received >= largestFile {
		return errors.New("the caller received the whole file, and the logs say that the server cut it")
	}

	return nil
}

func (d download) isLogged() (bool, error) {
	lines, err := d.server.Output.Lines()

	return slices.ContainsFunc(lines, func(line program.Line) bool {
		return line["request_id"] == d.RequestID && line["event.name"] == "http.request"
	}), err
}

// endsInLogs checks that the request has one line of its end, with the status that was sent and this reason, and that
// the server writes no error. The reason is nil when the caller received everything.
func (d download) endsInLogs(ctx context.Context, reason any) error {
	// It also waits for a second line, which would come too late.
	lines, err := d.server.Output.WaitForRequestLines(ctx, d.RequestID)
	if err != nil {
		return err
	}

	ends := slices.DeleteFunc(lines, func(line program.Line) bool { return line["event.name"] != "http.request" })
	if len(ends) != 1 {
		return fmt.Errorf("%d lines http.request for one request, expected 1", len(ends))
	}

	end := ends[0]
	if end["level"] != "info" || end["http.response.status_code"] != float64(http.StatusOK) ||
		end["event.reason"] != reason {
		return fmt.Errorf("expected the level info, the status 200 and the reason %v: %v", reason, end)
	}

	return d.hasNoError()
}

func (d download) hasNoError() error {
	lines, err := d.server.Output.Lines()

	for _, line := range lines {
		if line["level"] == "error" {
			return fmt.Errorf("the server wrote an error: %v", line)
		}
	}

	return err
}
