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
				answersWithinASecond(ctx, workerClient, "/health/live"),
				answersWithinASecond(ctx, workerClient, "/health/ready"),
				answersWithinASecond(ctx, workerClient, "/metrics"),
			)

			time.Sleep(quietTime / 4)
		}

		return errors.Join(failures...)
	})
}

func answersWithinASecond(ctx context.Context, client api.Client, address string) error {
	asked := time.Now()

	answer := client.Get(ctx, address)
	if err := answer.Failure(); err != nil {
		return err
	}

	if answer.Status != http.StatusOK && answer.Status != http.StatusNoContent {
		return answer.Wrong("the status is %d", answer.Status)
	}

	if waited := time.Since(asked); waited > time.Second {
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
			oldestJobWaits(ctx, worker, 2*quietTime, time.Since(started)+time.Second),
			askUntilRight(ctx, func() error { return oneOrderIsBlocked(ctx, worker, time.Since(started)+time.Second) }),
			server.changePrinter(ctx, printerReady),
			server.waitUntilPrinted(ctx, held, fragileNote+",next"),
			askUntilRight(ctx, func() error { return oldestJobWaits(ctx, worker, 0, 0) }),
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

func oneOrderIsBlocked(ctx context.Context, worker *program.Server, longest time.Duration) error {
	page, err := metrics.Read(ctx, worker.Metrics)
	if err != nil {
		return err
	}

	seconds, err := page.Value("events_blocked_seconds", nil)
	if err == nil && (seconds <= 0 || seconds > longest.Seconds()) {
		err = fmt.Errorf("an order is blocked for %g seconds, expected more than 0 and %s at most", seconds, longest)
	}

	return err
}

func oldestJobWaits(ctx context.Context, worker *program.Server, shortest, longest time.Duration) error {
	page, err := metrics.Read(ctx, worker.Metrics)
	if err != nil {
		return err
	}

	seconds, err := page.Value("events_oldest_pending_seconds", nil)
	if err == nil && (seconds < shortest.Seconds() || seconds > longest.Seconds()) {
		err = fmt.Errorf("the oldest job waits for %g seconds, expected %s to %s", seconds, shortest, longest)
	}

	return err
}
