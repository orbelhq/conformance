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
			Rules: []string{"O23"}, Step: 9, Run: onReportingServer(sendsOnlyUnexpectedFailures)},
		{Says: "sends to SENTRY_DSN nothing of what a caller sent, and not where the caller is",
			Rules: []string{"O24"}, Step: 9, Run: onReportingServer(sendsNothingOfTheCaller)},
		{Says: "sends its last failure to SENTRY_DSN before it ends",
			Rules: []string{"P11", "O23"}, Step: 9, Run: onReportingServer(sendsItsLastFailure)},
		{Says: "answers as fast, and stops as well, when the service of SENTRY_DSN is silent",
			Rules: []string{"O25", "P11"}, Step: 9, Run: ignoresASilentFailureService},
		{Says: "answers as fast when the service of SENTRY_DSN refuses, or cuts the connection",
			Rules: []string{"O25"}, Step: 9, Run: ignoresABrokenFailureService},
	}
}

// reportingServer is a server that sends its failures to a service of the suite.
type reportingServer struct {
	process *program.Server
	client  api.Client
	service *sentry.Receiver
}

func onReportingServer(run func(context.Context, reportingServer) error) func(context.Context, Witness) error {
	return func(ctx context.Context, witness Witness) error {
		var service sentry.Receiver

		check := onServerReportingTo(&service, func(ctx context.Context, process *program.Server) error {
			return run(ctx, reportingServer{process, api.Client{Address: process.Address}, &service})
		})

		return check(ctx, witness)
	}
}

// onServerReportingTo starts a service that answers as it is told, and a server that sends its failures there.
func onServerReportingTo(
	answers http.Handler, run func(context.Context, *program.Server) error,
) func(context.Context, Witness) error {
	return func(ctx context.Context, witness Witness) error {
		service := httptest.NewServer(answers)
		defer service.Close()

		host := service.Listener.Addr().String()

		return onNewSQLiteServer(program.Settings{
			"SENTRY_DSN": sentry.DSN(host), "ALLOWED_PRIVATE_HOSTS": host, "TRUSTED_PROXIES": "127.0.0.1",
		}, run)(ctx, witness)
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

// sendsNothingOfTheCaller sends the same secrets as the check of the logs, in more headers. One of the requests fails.
func sendsNothingOfTheCaller(ctx context.Context, server reportingServer) error {
	for _, request := range requestsWithSecrets() {
		maps.Copy(request.Headers, map[string]string{
			"X-Forwarded-For": callerAddress, "User-Agent": "browser-zebra", "X-Color": "stripes-zebra",
		})

		if err := server.client.Send(ctx, request).Failure(); err != nil {
			return err
		}
	}

	err := server.waitForFailures(ctx, 1, outerFailure)

	time.Sleep(quietTime)

	reports, readErr := server.service.Reports()
	err = errors.Join(err, readErr)

	for _, report := range reports {
		err = errors.Join(err, holdsNothingOfTheCaller(report))
	}

	return err
}

func holdsNothingOfTheCaller(report sentry.Report) error {
	for _, private := range []string{"zebra", callerAddress} {
		if before, _, isThere := strings.Cut(report.Text, private); isThere {
			return fmt.Errorf("a report holds %q, after %q", private, before[max(0, len(before)-200):])
		}
	}

	for _, failure := range report.Failures {
		if fields := failure.PrivateFields(); len(fields) > 0 {
			return fmt.Errorf("a failure tells about its caller, in %q", fields)
		}
	}

	return nil
}

func sendsItsLastFailure(ctx context.Context, server reportingServer) error {
	last := server.fail(ctx)

	err := errors.Join(
		last.Refuses(http.StatusInternalServerError),
		server.process.AskToStop(),
		endsBackgroundWork(ctx, server.process, last),
	)

	count, countErr := server.countFailures(outerFailure)
	if err == nil && count == 0 {
		err = errors.New("the program ended, and its last failure was not sent")
	}

	return errors.Join(err, countErr)
}
