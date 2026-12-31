package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/metrics"
	"github.com/orbelhq/conformance/program"
)

func workerHealth() []Check {
	return []Check{
		{Says: "answers about the health of the worker while it works, on its internal port",
			Rules: []string{"F22"}, Step: 8, Run: onPostgreSQLNotes(answersWhileItWorks)},
		{Says: "says how long the oldest job of the background work waits, and since when one order is blocked",
			Rules: []string{"F22", "F24", "O18"}, Step: 8, Run: onNoteWitness(measuresTheOldestJob)},
		{Says: "does not say that an order is blocked while its first job works",
			Rules: []string{"F24", "O18"}, Step: 8, Run: onPostgreSQLNotes(countsOnlyFailedJobsAsBlocking)},
	}
}

// answersWhileItWorks uses PostgreSQL: a slow text holds SQLite, and the worker would do one job at a time.
func answersWhileItWorks(ctx context.Context, server noteServer) error {
	if _, err := server.placeOrders(ctx, 100, slowNote); err != nil {
		return err
	}

	return server.whilePrinterWorks(ctx, func(worker *program.Server) error {
		workerClient := api.Client{Address: worker.Metrics}

		err := askUntilRight(ctx, func() error { return workerClient.Get(ctx, "/health/live").Failure() })
		if err != nil {
			return err
		}

		var failures []error

		for range 8 {
			failures = append(
				failures,
				answersWithinHalfAPrinting(ctx, workerClient, "/health/live"),
				answersWithinHalfAPrinting(ctx, workerClient, "/health/ready"),
				answersWithinHalfAPrinting(ctx, workerClient, "/metrics"),
			)

			time.Sleep(quietTime / 4)
		}

		return errors.Join(failures...)
	})
}

// answersWithinHalfAPrinting leaves time to a slow machine. An address that waits for the end of each printing takes
// longer in one of the rounds.
func answersWithinHalfAPrinting(ctx context.Context, client api.Client, address string) error {
	asked := time.Now()

	answer := client.Get(ctx, address)
	if err := answer.Failure(); err != nil {
		return err
	}

	if answer.Status != http.StatusOK && answer.Status != http.StatusNoContent {
		return answer.Wrong("the status is %d", answer.Status)
	}

	if waited := time.Since(asked); waited > printingTime/2 {
		return fmt.Errorf("%s of the worker answered after %s", address, waited)
	}

	return nil
}

// measuresTheOldestJob blocks one job. A second one comes later behind it: its age is not the one to show.
func measuresTheOldestJob(ctx context.Context, server noteServer) error {
	started := time.Now()

	held, free, err := server.placeTwoOrders(ctx, fragileNote)
	if err = errors.Join(err, server.changePrinter(ctx, printerJammed)); err != nil {
		return err
	}

	return server.whileRuns(ctx, program.Work, func(worker *program.Server) error {
		err := errors.Join(server.waitUntilPrinted(ctx, free, "free,more"), server.waitUntilCounted(ctx, held, 1))

		time.Sleep(2 * quietTime)

		return errors.Join(
			err,
			server.addNote(ctx, held, "next"),
			oldestJobWaitsSince(ctx, worker, started),
			askUntilRight(ctx, func() error { return oneOrderIsBlockedSince(ctx, worker, started) }),
			server.changePrinter(ctx, printerReady),
			server.waitUntilPrinted(ctx, held, fragileNote+",next"),
			waitUntilMetricIs(ctx, worker.Metrics, 0, "events_oldest_pending_seconds"),
			waitUntilMetricIs(ctx, worker.Metrics, 0, "events_blocked_seconds"),
		)
	})
}

func countsOnlyFailedJobsAsBlocking(ctx context.Context, server noteServer) error {
	if _, err := server.placeOrder(ctx, slowNote, "next"); err != nil {
		return err
	}

	return server.whilePrinterWorks(ctx, func(worker *program.Server) error {
		time.Sleep(quietTime)

		page, err := metrics.Read(ctx, worker.Metrics)

		return errors.Join(err, page.Is(0, "events_blocked_seconds", nil))
	})
}

func oneOrderIsBlockedSince(ctx context.Context, worker *program.Server, started time.Time) error {
	seconds, err := workerMetric(ctx, worker, "events_blocked_seconds")
	longest := longestAge(started)

	if err == nil && (seconds <= 0 || seconds > longest.Seconds()) {
		err = fmt.Errorf("an order is blocked for %g seconds, expected more than 0 and %s at most", seconds, longest)
	}

	return err
}

func oldestJobWaitsSince(ctx context.Context, worker *program.Server, started time.Time) error {
	const shortest = 2 * quietTime

	seconds, err := workerMetric(ctx, worker, "events_oldest_pending_seconds")
	longest := longestAge(started)

	if err == nil && (seconds < shortest.Seconds() || seconds > longest.Seconds()) {
		err = fmt.Errorf("the oldest job waits for %g seconds, expected %s to %s", seconds, shortest, longest)
	}

	return err
}

func workerMetric(ctx context.Context, worker *program.Server, name string) (float64, error) {
	page, err := metrics.Read(ctx, worker.Metrics)
	if err != nil {
		return 0, err
	}

	return page.Value(name, nil)
}

// longestAge is read after the answer, which may be slow. A core may round its dates to the second.
func longestAge(started time.Time) time.Duration {
	return time.Since(started) + time.Second
}
