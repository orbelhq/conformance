package checks

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
	"github.com/orbelhq/conformance/sentry"
)

const callerAddress = "203.0.113.9"

func failureReports() []Check {
	return []Check{
		{Says: "sends to SENTRY_DSN the failures that nobody expected, and no refusal",
			Rules: []string{"O23"}, Step: 9, Run: onReportingServer(nil, sendsOnlyUnexpectedFailures)},
		{Says: "sends to SENTRY_DSN nothing of its callers, and nothing that a library adds by itself",
			Rules: []string{"O24"}, Step: 9, Run: onReportingServer(nil, sendsNothingOfTheCaller)},
	}
}

// reportingServer is a server that sends its failures to a service of the suite.
type reportingServer struct {
	process *program.Server
	client  api.Client
	service *sentry.Receiver
}

func onReportingServer(
	more program.Settings, run func(context.Context, reportingServer) error,
) func(context.Context, Witness) error {
	return func(ctx context.Context, witness Witness) error {
		var receiver sentry.Receiver

		service := httptest.NewServer(&receiver)
		defer service.Close()

		host := service.Listener.Addr().String()

		settings := program.Settings{
			"SENTRY_DSN": sentry.DSN(host), "ALLOWED_PRIVATE_HOSTS": host, "TRUSTED_PROXIES": "127.0.0.1",
		}
		maps.Copy(settings, more)

		return onNewSQLiteServer(settings, func(ctx context.Context, process *program.Server) error {
			return run(ctx, reportingServer{process, api.Client{Address: process.Address}, &receiver})
		})(ctx, witness)
	}
}

func (s reportingServer) fail(ctx context.Context) api.Answer {
	return s.client.Post(ctx, failures, `{"text":"hello"}`)
}

// sendsOnlyUnexpectedFailures waits after the refusals: one of them that is sent late arrives during this time.
func sendsOnlyUnexpectedFailures(ctx context.Context, server reportingServer) error {
	err := errors.Join(
		server.client.Get(ctx, "/v1/unknown").Refuses(http.StatusNotFound),
		server.client.Get(ctx, countries+"france").Refuses(http.StatusUnprocessableEntity),
		server.client.Get(ctx, countries+"XX").Refuses(http.StatusConflict),
		server.client.Get(ctx, countries+"ZZ").Refuses(http.StatusNotFound),
		server.client.Post(ctx, visits, "{").Refuses(http.StatusBadRequest),
	)

	time.Sleep(quietTime)

	if sent, readErr := server.countFailures(""); readErr != nil || sent > 0 {
		return errors.Join(err, readErr, fmt.Errorf("%d refusals were sent as failures", sent))
	}

	return errors.Join(
		err,
		server.fail(ctx).Refuses(http.StatusInternalServerError),
		server.waitForFailures(ctx, 1, outerFailure),
		server.client.Get(ctx, unwritable).Refuses(http.StatusInternalServerError),
		server.waitForFailures(ctx, 2, ""),
	)
}

// countFailures counts those that arrived and hold this message.
func (s reportingServer) countFailures(message string) (int, error) {
	reports, err := s.service.Reports()
	count := 0

	for _, report := range reports {
		count += report.Count(message)
	}

	return count, err
}

func (s reportingServer) waitForFailures(ctx context.Context, expected int, message string) error {
	return askUntilRight(ctx, func() error {
		count, err := s.countFailures(message)
		if err == nil && count < expected {
			err = fmt.Errorf("%d failures that hold %q were sent, expected %d", count, message, expected)
		}

		return err
	})
}

// requestsWithPrivateHeaders are the same requests as in the check of the logs, with more headers.
func requestsWithPrivateHeaders() []api.Request {
	requests := requestsWithSecrets()
	for _, request := range requests {
		maps.Copy(request.Headers, map[string]string{
			"X-Forwarded-For": callerAddress, "User-Agent": "browser-zebra", "X-Color": "stripes-zebra",
		})
	}

	return requests
}

// sendsNothingOfTheCaller sends requests of which one fails, then stops the server: some libraries wait for this moment
// to send the rest.
func sendsNothingOfTheCaller(ctx context.Context, server reportingServer) error {
	var last api.Answer

	for _, request := range requestsWithPrivateHeaders() {
		last = server.client.Send(ctx, request)
		if last.Failure() != nil {
			return last.Failure()
		}
	}

	err := errors.Join(
		server.waitForFailures(ctx, 1, outerFailure),
		server.process.AskToStop(),
		endsBackgroundWork(ctx, server.process, last),
	)

	reports, readErr := server.service.Reports()
	err = errors.Join(err, readErr)

	for _, report := range reports {
		err = errors.Join(err, holdsNothingOfTheCaller(report))
	}

	return err
}

// hasNothingPrivate looks for the secrets that the requests hold, and for the address of their caller.
func hasNothingPrivate(sent string) error {
	for _, private := range []string{"zebra", callerAddress} {
		if before, _, isThere := strings.Cut(sent, private); isThere {
			return fmt.Errorf("%q was sent, after %q", private, before[max(0, len(before)-200):])
		}
	}

	return nil
}

func holdsNothingOfTheCaller(report sentry.Report) error {
	if err := hasNothingPrivate(report.Text); err != nil {
		return err
	}

	if report.HoldsSession() {
		return errors.New("a report holds the sessions that the libraries of Sentry add by themselves")
	}

	for _, failure := range report.Failures {
		if fields := failure.ForbiddenFields(); len(fields) > 0 {
			return fmt.Errorf("a failure holds %q", fields)
		}
	}

	return nil
}

// sendsItsLastFailure works on a server that ends at once: during the 5 seconds of notice, a core that empties nothing
// could send its failures by chance.
func sendsItsLastFailure(ctx context.Context, server reportingServer) error {
	last := server.fail(ctx)

	err := errors.Join(
		last.Refuses(http.StatusInternalServerError),
		stopsAtOnce(ctx, server.process),
	)

	count, countErr := server.countFailures(outerFailure)
	if err == nil && count == 0 {
		err = errors.New("the program ended, and its last failure was not sent")
	}

	return errors.Join(err, countErr)
}
