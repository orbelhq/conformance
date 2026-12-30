package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/orbelhq/conformance/otlp"
	"github.com/orbelhq/conformance/program"
)

// backgroundReports checks what the worker sends to the two services that observe a program.
func backgroundReports() []Check {
	return []Check{
		{Says: "sends to SENTRY_DSN the first failure of a job, and not the next one",
			Rules: []string{"O23"}, Step: 9, Run: onFragileNote(printerJammed, reportsOnlyTheFirstFailure)},
		{Says: "sends nothing to SENTRY_DSN when a refusal of the business sets a job aside",
			Rules: []string{"O23", "F10"}, Step: 9, Run: onFragileNote(printerLocked, reportsNoRefusal)},
		{Says: "sends to SENTRY_DSN the first failure of a job, then the one that sets it aside",
			Rules: []string{"O23", "F9"}, Step: 10, Run: reportsTheLastFailure},
		{Says: "sends the spans of a job in the trace of the request that caused it",
			Rules: []string{"O22", "O10"}, Step: 9, Run: onWitnessInJobs(onSQLiteProject(tracesAJob))},
	}
}

// onFragileNote gives a check a worker whose only job that uses the printer cannot succeed.
func onFragileNote(
	printer string, run func(context.Context, *program.Server, *failureService) error,
) func(context.Context, Witness) error {
	return onWitnessInJobs(onSQLiteProject(func(ctx context.Context, own project) error {
		service := startFailureService()
		defer service.server.Close()

		return own.withServer(ctx, service.settings(), func(ctx context.Context, running projectServer) error {
			server := noteServer{running.project, running.client}

			_, err := server.placeOrder(ctx, fragileNote)
			if err = errors.Join(err, server.changePrinter(ctx, printer)); err != nil {
				return err
			}

			return server.whileRuns(ctx, program.Work, func(worker *program.Server) error {
				return run(ctx, worker, service)
			})
		})
	}))
}

func reportsOnlyTheFirstFailure(ctx context.Context, worker *program.Server, service *failureService) error {
	return errors.Join(
		askUntilRight(ctx, func() error { return service.receivedExactly(1) }),
		triesAJobAgain(ctx, worker),
		sleep(ctx, quietTime),
		service.receivedExactly(1),
	)
}

func reportsNoRefusal(ctx context.Context, worker *program.Server, service *failureService) error {
	return errors.Join(
		waitForLine(ctx, worker, "job.set_aside", "error"),
		sleep(ctx, quietTime),
		service.receivedExactly(0),
	)
}

// triesAJobAgain waits for a second failure in the logs.
func triesAJobAgain(ctx context.Context, worker *program.Server) error {
	return askUntilRight(ctx, func() error {
		count, err := countLines(worker, "job.failed", "warn")
		if err == nil && count < 2 {
			err = fmt.Errorf("the logs tell %d failures of a job, expected 2 or more", count)
		}

		return err
	})
}

func reportsTheLastFailure(ctx context.Context, witness Witness) error {
	service := startFailureService()
	defer service.server.Close()

	return onFailingCall(service.settings(), func(ctx context.Context, call failingCall) error {
		// One more try may already be due when the last one that is awaited ends.
		err := errors.Join(call.reachTries(ctx, maximumTries-2), service.receivedExactly(1))
		if err != nil {
			return err
		}

		return errors.Join(
			call.reachTries(ctx, maximumTries),
			askUntilRight(ctx, func() error { return service.receivedExactly(2) }),
			sleep(ctx, quietTime),
			service.receivedExactly(2),
		)
	})(ctx, witness)
}

// tracesAJob starts the worker once the server has sent its own spans: the next ones can only come from the worker.
func tracesAJob(ctx context.Context, own project) error {
	collector := startTraceCollector()
	defer collector.server.Close()

	return own.withServer(ctx, collector.settings(), func(ctx context.Context, running projectServer) error {
		server := noteServer{running.project, running.client}

		order, err := server.placeOrder(ctx)
		if err != nil {
			return err
		}

		added := server.sendNote(ctx, order, "traced")
		if err = added.Is(http.StatusNoContent); err != nil {
			return err
		}

		isSent := func(trace) error { return nil }

		err = errors.Join(collector.waitForTrace(ctx, running.process, added, isSent), sleep(ctx, quietTime))
		if err != nil {
			return err
		}

		line, err := requestLine(ctx, Witness{Server: running.process}, added)
		if err != nil {
			return err
		}

		traceID := fmt.Sprint(line["trace_id"])
		before, err := collector.SpansOf(traceID)

		return errors.Join(err, server.whileWorkerRuns(ctx, func() error {
			return askUntilRight(ctx, func() error { return collector.hasNewStatement(traceID, before) })
		}))
	})
}

// hasNewStatement looks for an SQL access that hangs from a span of this trace, and that was not there before.
func (c *traceCollector) hasNewStatement(traceID string, before []otlp.Span) error {
	spans, err := c.SpansOf(traceID)
	if err != nil {
		return err
	}

	isNew := func(span otlp.Span) bool {
		return isStatement(span) && hasSpan(spans, span.Parent) && !hasSpan(before, span.ID)
	}

	if !slices.ContainsFunc(spans, isNew) {
		return fmt.Errorf("the worker sent no SQL access in the trace %s, which has %d spans", traceID, len(spans))
	}

	return nil
}

func hasSpan(spans []otlp.Span, id string) bool {
	return slices.ContainsFunc(spans, func(one otlp.Span) bool { return one.ID == id })
}
