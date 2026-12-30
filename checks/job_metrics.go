package checks

import (
	"context"
	"errors"
	"fmt"

	"github.com/orbelhq/conformance/metrics"
	"github.com/orbelhq/conformance/program"
)

func jobMetrics() []Check {
	return []Check{
		{Says: "counts the events of the business, and the jobs that wait or are set aside, even without a worker",
			Rules: []string{"O18"}, Step: 9, Run: onWitnessInJobs(onSQLiteProject(countsEventsAndJobs))},
	}
}

// countsEventsAndJobs lets the two other listeners finish: the printing alone fails, so one job waits, for one event.
func countsEventsAndJobs(ctx context.Context, own project) error {
	return own.withServer(ctx, nil, func(ctx context.Context, server projectServer) error {
		notes := noteServer{own, server.client}

		order, err := notes.placeOrder(ctx, fragileNote)
		if err = errors.Join(err, notes.changePrinter(ctx, printerJammed), notes.addRefusedNote(ctx, order)); err != nil {
			return err
		}

		if err := hasJobsWithoutWorker(ctx, server.process.Metrics); err != nil {
			return err
		}

		return notes.whileWorkerRuns(ctx, func() error {
			return errors.Join(
				waitUntilJobsAre(ctx, server.process.Metrics, 1, 0),
				notes.changePrinter(ctx, printerLocked),
				waitUntilMetricIs(ctx, server.process.Metrics, 1, "orbel_events_dead"),
				notes.changePrinter(ctx, printerReady),
				notes.succeeds(ctx, program.RetryJobs),
				waitUntilJobsAre(ctx, server.process.Metrics, 0, 0),
				waitUntilMetricIs(ctx, server.process.Metrics, 1, "orbel_events_total"),
			)
		})
	})
}

// hasJobsWithoutWorker expects one or more jobs: this event has three listeners.
func hasJobsWithoutWorker(ctx context.Context, address string) error {
	return askUntilRight(ctx, func() error {
		page, err := metrics.Read(ctx, address)
		if err != nil {
			return err
		}

		return errors.Join(
			isAboveZero(page, "orbel_events_pending"),
			isAboveZero(page, "orbel_events_oldest_pending_seconds"),
			page.Is(1, "orbel_events_total", metrics.Labels{"event": noteEvent}),
		)
	})
}

func isAboveZero(page metrics.Page, name string) error {
	value, err := page.Value(name, nil)
	if err == nil && value <= 0 {
		err = fmt.Errorf("%s is %g, and no worker did the jobs", name, value)
	}

	return err
}

func waitUntilJobsAre(ctx context.Context, address string, waiting, setAside float64) error {
	return errors.Join(
		waitUntilMetricIs(ctx, address, waiting, "orbel_events_pending"),
		waitUntilMetricIs(ctx, address, setAside, "orbel_events_dead"),
	)
}

func waitUntilMetricIs(ctx context.Context, address string, expected float64, name string) error {
	return askUntilRight(ctx, func() error {
		page, err := metrics.Read(ctx, address)

		return errors.Join(err, page.Is(expected, name, nil))
	})
}
