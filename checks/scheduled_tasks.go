package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/program"
)

const (
	// scheduleCheckLimit is enough for the checks that wait for a few minutes of the clock.
	scheduleCheckLimit = 9 * time.Minute
	// timeToAct is what a worker may take to do a task after its time came.
	timeToAct = 10 * time.Second
)

func scheduledTasks() []Check {
	return slices.Concat(
		eachOn(onWitnessInSchedules, onEachDatabase(Check{
			Says:  "does a task once each time that it comes, with two workers, and gives it this time",
			Rules: []string{"F13", "F17", "F34"}, Step: 8, Limit: scheduleCheckLimit,
		}, onScheduleProject(doesATaskOnceEachMinute))),
		[]Check{
			{Says: "skips the time of a task that still runs, says it in the logs, then goes on",
				Rules: []string{"F14"}, Step: 8, Limit: scheduleCheckLimit, Run: onWitnessInSchedules(
					onProjectWithDatabase(databases.PostgreSQL(postgreSQL), onScheduleProject(skipsATaskThatStillRuns)),
				)},
			{Says: "replaces a task that waits for a new try when its next time comes",
				Rules: []string{"F9", "F14"}, Step: 8, Limit: scheduleCheckLimit,
				Run: onScheduleWitness(replacesATaskThatWaits)},
			{Says: "does a task once for each thing that a query gives, and doubles none that still waits",
				Rules: []string{"F33"}, Step: 8, Limit: scheduleCheckLimit, Run: onScheduleWitness(doesATaskForEachInvoice)},
		},
	)
}

func doesATaskOnceEachMinute(ctx context.Context, server scheduleServer) error {
	return server.whileTwoWorkersRun(ctx, func(...*program.Server) error {
		if _, err := server.waitForReadings(ctx, 2, "main"); err != nil {
			return err
		}

		time.Sleep(timeToAct)

		times, err := server.scheduledTimesOf(ctx, "main")
		if err == nil {
			err = areAMinuteApart(times)
		}

		return errors.Join(err, server.hasReadingsOfSystem(ctx))
	})
}

func (s scheduleServer) hasReadingsOfSystem(ctx context.Context) error {
	readings, err := s.listReadings(ctx)
	for _, reading := range readings {
		if reading.CallerID != "system" {
			err = fmt.Errorf("the identifier of the caller of a task is %q, expected `system`", reading.CallerID)
		}
	}

	return err
}

func areAMinuteApart(times []time.Time) error {
	for number, scheduled := range times[1:] {
		if apart := scheduled.Sub(times[number]); !isWithinOneSecond(apart, time.Minute) {
			return fmt.Errorf("two readings are %s apart, expected one minute: %v", apart, times)
		}
	}

	return nil
}

// isWithinOneSecond accepts one second more or less: a core may keep the times of its schedules in whole seconds.
func isWithinOneSecond(length, expected time.Duration) bool {
	return (length - expected).Abs() <= time.Second
}

// skipsATaskThatStillRuns uses PostgreSQL: a reading that lasts holds SQLite, and nobody could see the next time come.
func skipsATaskThatStillRuns(ctx context.Context, server scheduleServer) error {
	if err := server.changeMeter(ctx, meterSlow); err != nil {
		return err
	}

	return server.whileTwoWorkersRun(ctx, func(workers ...*program.Server) error {
		if err := waitForEvent(ctx, meterBusyEvent, workers...); err != nil {
			return err
		}

		time.Sleep(timeToAct)

		lines := countLinesNaming(workers, "ReadMeter")

		time.Sleep(time.Minute)

		if count := countEventsOf(workers, meterBusyEvent); count != 1 {
			return fmt.Errorf("the task began %d times in more than a minute, while the first one still runs", count)
		}

		if countLinesNaming(workers, "ReadMeter") == lines {
			return errors.New("no line of the logs names the task whose time was skipped")
		}

		return server.goesOnAfterTheSkippedTime(ctx)
	})
}

func (s scheduleServer) goesOnAfterTheSkippedTime(ctx context.Context) error {
	if _, err := s.waitForReadings(ctx, 1, "main"); err != nil {
		return err
	}

	finished := time.Now()

	if err := s.changeMeter(ctx, meterReady); err != nil {
		return err
	}

	times, err := s.waitForReadings(ctx, 2, "main")
	if err != nil {
		return err
	}

	// The slow reading ended a little before the check saw it.
	if wait := times[1].Sub(finished); wait < 0 || wait > time.Minute+timeToAct/2 {
		return fmt.Errorf("the slow reading ended at %s, expected the first time after it: %v", finished, times)
	}

	return nil
}

// replacesATaskThatWaits lets a task fail for more than a minute: only the one of the last time may succeed.
func replacesATaskThatWaits(ctx context.Context, server scheduleServer) error {
	if err := server.changeMeter(ctx, meterBroken); err != nil {
		return err
	}

	return server.whileTwoWorkersRun(ctx, func(workers ...*program.Server) error {
		err := waitForEvent(ctx, meterBrokenEvent, workers...)
		if err != nil {
			return err
		}

		failed := time.Now()

		time.Sleep(time.Minute + timeToAct)

		err = server.changeMeter(ctx, meterReady)
		if err != nil {
			return err
		}

		_, err = server.waitForReadings(ctx, 1, "main")
		if err != nil {
			return err
		}

		// The task of the first time, if it still waited, would try again in this time.
		time.Sleep(2 * time.Minute)

		times, err := server.scheduledTimesOf(ctx, "main")
		if err == nil && times[0].Before(failed) {
			err = fmt.Errorf("a task that its next time replaced was done: %v, failed at %s", times, failed)
		}

		return err
	})
}

func doesATaskForEachInvoice(ctx context.Context, server scheduleServer) error {
	first, firstErr := server.writeInvoice(ctx, `{}`)
	blocked, blockedErr := server.writeInvoice(ctx, `{"isBlocked":true}`)

	last, lastErr := server.writeInvoice(ctx, `{}`)
	if err := errors.Join(firstErr, blockedErr, lastErr); err != nil {
		return err
	}

	return server.whileTwoWorkersRun(ctx, func(...*program.Server) error {
		err := errors.Join(server.waitForReminder(ctx, first), server.waitForReminder(ctx, last))

		// The blocked invoice still waits when the next time comes.
		time.Sleep(time.Minute + timeToAct)

		err = errors.Join(
			err,
			server.hasReminders(ctx, blocked, 0),
			server.client.Post(ctx, invoices+"/"+blocked+"/unblock", "{}").Is(http.StatusNoContent),
			server.waitForReminder(ctx, blocked),
		)

		time.Sleep(time.Minute + timeToAct)

		return errors.Join(
			err, server.hasReminders(ctx, first, 1), server.hasReminders(ctx, blocked, 1), server.hasReminders(ctx, last, 1),
		)
	})
}

func (s scheduleServer) writeInvoice(ctx context.Context, body string) (string, error) {
	var written struct {
		ID string `json:"id"`
	}

	err := s.client.Post(ctx, invoices, body).Read(http.StatusCreated, &written)

	return written.ID, err
}

func (s scheduleServer) hasReminders(ctx context.Context, invoice string, count int) error {
	var view struct {
		ReminderCount int `json:"reminderCount"`
	}

	answer := s.client.Get(ctx, invoices+"/"+invoice)

	err := answer.Read(http.StatusOK, &view)
	if err == nil && view.ReminderCount != count {
		err = answer.Wrong("the invoice should have %d reminders", count)
	}

	return err
}

// waitForReminder leaves time for a new try: each delay is longer than the one before.
func (s scheduleServer) waitForReminder(ctx context.Context, invoice string) error {
	return askWithin(ctx, 4*time.Minute, func() error { return s.hasReminders(ctx, invoice, 1) })
}
