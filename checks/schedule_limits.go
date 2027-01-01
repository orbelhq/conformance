package checks

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/metrics"
	"github.com/orbelhq/conformance/program"
)

const (
	// scheduledThingsLimit is how many things a task does at each time, and manyInvoices is how many the file of the
	// witness creates. The difference is more than the jobs of the other tasks.
	scheduledThingsLimit = 100_000
	manyInvoices         = 100_010
	// firstOfManyInvoices is the only one of them that is not cancelled.
	firstOfManyInvoices = "00000000-0000-7000-8000-000000000001"
)

func scheduleLimits() []Check {
	return []Check{
		{Says: "refuses to start when an action has two schedules",
			Rules: []string{"F14"}, Step: 8, Run: onWitnessInSchedules(
				refusesFaultyWitness("two-schedules", startRefusal{says: []string{"ReadMeter"}}),
			)},
		{Says: "does not double the job of a thing that was set aside when the next time comes",
			Rules: []string{"F11", "F33"}, Step: 8, Limit: scheduleCheckLimit,
			Run: onScheduleWitness(doublesNoJobSetAside)},
		{Says: "does the first 100,000 things that a query gives, and says in the logs that there are more",
			Rules: []string{"F33"}, Step: 9, Limit: scheduleCheckLimit,
			Run: onWitnessInSchedules(onPostgreSQLProject(limitsTheThingsOfATask))},
	}
}

// doublesNoJobSetAside waits for the next time: the readings of the meter show that it came.
func doublesNoJobSetAside(ctx context.Context, server scheduleServer) error {
	if _, err := server.writeInvoice(ctx, `{"isCancelled":true}`); err != nil {
		return err
	}

	return server.whileRuns(ctx, program.Work, func(worker *program.Server) error {
		oneSetAside := eventLines{"job.set_aside", "error", 1}

		err := askWithin(ctx, 2*time.Minute, func() error { return checkLines(worker, oneSetAside) })
		if err != nil {
			return err
		}

		readings, err := server.scheduledTimesOf(ctx, "main")
		if err != nil {
			return err
		}

		_, err = server.waitForReadings(ctx, len(readings)+1, "main")

		time.Sleep(timeToAct)

		return errors.Join(
			err, checkLines(worker, oneSetAside), waitUntilJobsAre(ctx, worker.Metrics, 0, 1),
		)
	})
}

// limitsTheThingsOfATask reads the queue once the worker is stopped: no job then goes from one number to the other.
func limitsTheThingsOfATask(ctx context.Context, own project, database *databases.Database) error {
	err := errors.Join(own.succeeds(ctx, program.Migrate), own.runSQLFile(ctx, database, "many-invoices.sql"))
	if err != nil {
		return err
	}

	return onScheduleProject(func(ctx context.Context, server scheduleServer) error {
		err := server.whileRuns(ctx, program.Work, func(worker *program.Server) error {
			err := askWithin(ctx, 3*time.Minute, func() error { return wrote(worker, "schedule.limit_reached", "error") })
			if err != nil {
				return err
			}

			err = askWithin(ctx, 3*time.Minute, func() error { return server.hasReminders(ctx, firstOfManyInvoices, 1) })
			if err != nil {
				return err
			}

			if err = worker.AskToStop(); err != nil {
				return err
			}

			_, err = worker.WaitForExit(ctx, workerStopLimit)

			return err
		})
		if err != nil {
			return err
		}

		return askUntilRight(ctx, func() error { return server.hasJobsUpToTheLimit(ctx) })
	})(ctx, own)
}

// hasJobsUpToTheLimit expects a job for each of the first invoices, except the one that was reminded.
func (s scheduleServer) hasJobsUpToTheLimit(ctx context.Context) error {
	page, err := metrics.Read(ctx, s.process.Metrics)
	if err != nil {
		return err
	}

	waiting, waitingErr := page.Value("events_pending", nil)
	setAside, setAsideErr := page.Value("events_dead", nil)

	err = errors.Join(waitingErr, setAsideErr)
	if count := waiting + setAside; err == nil && (count < scheduledThingsLimit-1 || count >= manyInvoices-1) {
		err = fmt.Errorf("%g jobs for %d invoices, expected %d", count, manyInvoices, scheduledThingsLimit-1)
	}

	return err
}
