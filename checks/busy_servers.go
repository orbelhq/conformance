package checks

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/metrics"
	"github.com/orbelhq/conformance/program"
)

const (
	// allowedDelay is what a busy machine can add to a request, outside of its pause and of its queue.
	allowedDelay = 500 * time.Millisecond
	pauseRoute   = "/v1/pauses/{seconds}"
	pause        = time.Second
)

func busyServers() []Check {
	return []Check{
		{Says: "measures a request from its arrival, whatever time the caller gives",
			Rules: []string{"Y12", "O3"}, Step: 6, Run: onNewSQLiteServer(nil, ignoresTheTimeOfTheCaller)},
		{Says: "writes and counts each request of a busy server, with the time that it waited",
			Rules: []string{"Y12", "O3", "O18"}, Step: 9,
			Run: onNewSQLiteServer(program.Settings{"REQUESTS_PER_MINUTE": "1000"}, measuresEachRequestOfABusyServer)},
	}
}

// ignoresTheTimeOfTheCaller sends the headers that proxies write, and the one that the PHP core writes for itself.
func ignoresTheTimeOfTheCaller(ctx context.Context, server *program.Server) error {
	anHourAgo := time.Now().Add(-time.Hour)
	seconds, milliseconds := strconv.FormatInt(anHourAgo.Unix(), 10), strconv.FormatInt(anHourAgo.UnixMilli(), 10)

	return askForAPause(ctx, server, map[string]string{
		"X-Request-Start": "t=" + milliseconds, "X-Queue-Start": "t=" + seconds, "Arrived-At-Ms": milliseconds,
		"Date": anHourAgo.UTC().Format(http.TimeFormat),
	}).Is(http.StatusOK)
}

// timedAnswer is an answer, and how long its caller waited for it.
type timedAnswer struct {
	api.Answer
	elapsed time.Duration
}

// measuresEachRequestOfABusyServer sends more pauses than a server with a fixed number of threads handles at once.
// Another server makes nobody wait: its queue lasts zero.
func measuresEachRequestOfABusyServer(ctx context.Context, server *program.Server) error {
	const requests = 100

	var accepted, refused []timedAnswer

	var failures []error

	for _, answer := range atOnce(requests, func() timedAnswer { return askForAPause(ctx, server, nil) }) {
		if answer.Status == http.StatusServiceUnavailable {
			refused = append(refused, answer)
			failures = append(failures, isBusy(answer.Answer))
		} else {
			accepted = append(accepted, answer)
			failures = append(failures, answer.Is(http.StatusOK))
		}
	}

	return errors.Join(errors.Join(failures...), askUntilRight(ctx, func() error {
		page, err := metrics.Read(ctx, server.Metrics)

		return errors.Join(err, measuresThePauses(page, accepted), countsTheRefusals(page, len(refused)))
	}))
}

func measuresThePauses(page metrics.Page, accepted []timedAnswer) error {
	labels := metrics.Labels{"http_route": pauseRoute, "http_response_status_code": "200"}
	total, totalErr := page.Value(requestDuration+"_sum", labels)
	queue, queueErr := page.Value(
		"http_server_step_duration_seconds_sum", metrics.Labels{"http_route": pauseRoute, "step": "queue"},
	)

	var elapsed time.Duration
	for _, answer := range accepted {
		elapsed += answer.elapsed
	}

	requests := float64(len(accepted))
	allowed := requests * allowedDelay.Seconds()
	err := errors.Join(totalErr, queueErr, page.Is(requests, requestDuration+"_count", labels))

	if math.Abs(elapsed.Seconds()-total) > allowed || queue < elapsed.Seconds()-requests*pause.Seconds()-allowed {
		err = errors.Join(err, fmt.Errorf(
			"%g callers waited %s together, and the metrics say %g s, with %g s in the queue", requests, elapsed, total, queue,
		))
	}

	return err
}

// countsTheRefusals accepts more of them: a program that watches the server is refused too.
func countsTheRefusals(page metrics.Page, least int) error {
	var counted float64
	for _, series := range page.All(requestDuration+"_count", metrics.Labels{"http_response_status_code": "503"}) {
		counted += series.Value
	}

	if counted < float64(least) {
		return fmt.Errorf("%g answers are counted with the status 503, and the callers received %d", counted, least)
	}

	return nil
}

// askForAPause fails when the line of the request does not say what the caller saw.
func askForAPause(ctx context.Context, server *program.Server, headers map[string]string) timedAnswer {
	asked := time.Now()
	answer := api.Client{Address: server.Address}.Send(ctx, api.Request{
		Method: http.MethodGet, Path: "/v1/pauses/1", Headers: headers,
	})
	elapsed := time.Since(asked)

	line, err := requestLine(ctx, Witness{Server: server}, answer)
	if err == nil {
		err = lasted(line, elapsed)
	}

	if err != nil {
		answer = api.Failed(err)
	}

	return timedAnswer{answer, elapsed}
}

func lasted(line program.Line, elapsed time.Duration) error {
	written, isNumber := line["duration_ms"].(float64)
	if difference := elapsed - milliseconds(written); !isNumber || difference.Abs() > allowedDelay {
		return fmt.Errorf("the caller waited %s, and the line says another duration: %v", elapsed, line)
	}

	if milliseconds(written) < slowRequest {
		return saysNothingWhenFast(line)
	}

	steps, err := stepDurationsOf(line, stepNames())

	return errors.Join(err, stepsAddUpTo(steps, written), waitedOnlyInTheQueue(steps))
}

func waitedOnlyInTheQueue(steps map[string]float64) error {
	if _, isWritten := steps["queue"]; !isWritten {
		return fmt.Errorf("the line does not say how long the queue lasted: %v", steps)
	}

	for step, duration := range steps {
		longest := allowedDelay
		if step == "action" {
			longest += pause
		}

		if step != "queue" && milliseconds(duration) > longest {
			return fmt.Errorf("the step %s is too long: only the queue can wait: %v", step, steps)
		}
	}

	return nil
}

func milliseconds(number float64) time.Duration {
	return time.Duration(number * float64(time.Millisecond))
}
