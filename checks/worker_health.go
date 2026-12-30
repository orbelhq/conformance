package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

func workerHealth() []Check {
	return []Check{
		{Says: "answers about the health of the worker while it works, on its internal port",
			Rules: []string{"F22"}, Step: 8, Run: onPostgreSQLNotes(answersWhileItWorks)},
		{Says: "says how long the oldest job of the background work waits",
			Rules: []string{"F22"}, Step: 8, Run: onNoteWitness(measuresTheOldestJob)},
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
		workerClient := api.Client{Address: worker.Metrics}

		err := errors.Join(server.waitUntilPrinted(ctx, free, "free,more"), server.waitUntilCounted(ctx, held, 1))

		time.Sleep(2 * quietTime)

		return errors.Join(
			err,
			server.addNote(ctx, held, "next"),
			oldestJobWaits(ctx, workerClient, 2*quietTime, time.Since(started)+time.Second),
			server.changePrinter(ctx, printerReady),
			server.waitUntilPrinted(ctx, held, fragileNote+",next"),
			askUntilRight(ctx, func() error { return oldestJobWaits(ctx, workerClient, 0, 0) }),
		)
	})
}

func oldestJobWaits(ctx context.Context, worker api.Client, shortest, longest time.Duration) error {
	answer := worker.Get(ctx, "/metrics")
	if err := answer.Is(http.StatusOK); err != nil {
		return err
	}

	found := regexp.MustCompile(`(?m)^orbel_events_oldest_pending_seconds ([0-9.e+]+)$`).FindStringSubmatch(answer.Body)
	if found == nil {
		return answer.Wrong("the measure orbel_events_oldest_pending_seconds is missing")
	}

	seconds, err := strconv.ParseFloat(found[1], 64)
	if err == nil && (seconds < shortest.Seconds() || seconds > longest.Seconds()) {
		err = fmt.Errorf("the oldest job waits for %g seconds, expected %s to %s", seconds, shortest, longest)
	}

	return err
}
