package checks

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/orbelhq/conformance/program"
)

func scheduledTimes() []Check {
	return []Check{
		{Says: "does only the last time that a task missed while no worker ran, once",
			Rules: []string{"F15", "F17"}, Step: 8, Limit: scheduleCheckLimit,
			Run: onScheduleWitness(catchesUpTheLastMissedTime)},
		{Says: "gives an action its planned time, which follows the time zone of the schedule",
			Rules: []string{"F17"}, Step: 8, Limit: scheduleCheckLimit, Run: onScheduleWitness(readsHoursInTheTimeZone)},
	}
}

// catchesUpTheLastMissedTime stops the workers for more than two times, and starts others in the
// middle of a minute.
func catchesUpTheLastMissedTime(ctx context.Context, server scheduleServer) error {
	var before []time.Time

	err := server.whileTwoWorkersRun(ctx, func(...*program.Server) error {
		var err error

		before, err = server.waitForReadings(ctx, 1, "main")

		return err
	})
	if err != nil {
		return err
	}

	missed := before[0].Add(2 * time.Minute)
	time.Sleep(time.Until(missed.Add(2 * timeToAct)))

	return server.whileTwoWorkersRun(ctx, func(...*program.Server) error {
		if _, err := server.waitForReadings(ctx, 2, "main"); err != nil {
			return err
		}

		time.Sleep(timeToAct)

		times, err := server.scheduledTimesOf(ctx, "main")
		if err == nil && (len(times) != 2 || !isWithinOneSecond(times[1].Sub(missed), 0)) {
			err = fmt.Errorf("after the stop, the readings are for %v, expected the first one and %s", times, missed)
		}

		return err
	})
}

// readsHoursInTheTimeZone needs one minute: at any time, the hour in Tokyo is either even or odd. In UTC, it is always
// the opposite, because Tokyo is nine hours ahead all year.
func readsHoursInTheTimeZone(ctx context.Context, server scheduleServer) error {
	return server.whileWorkerRuns(ctx, func() error {
		if _, err := server.waitForReadings(ctx, 1, "even-hours", "odd-hours"); err != nil {
			return err
		}

		even, evenErr := server.scheduledTimesOf(ctx, "even-hours")
		odd, oddErr := server.scheduledTimesOf(ctx, "odd-hours")

		return errors.Join(evenErr, oddErr, areInHours(even, 0), areInHours(odd, 1))
	})
}

func areInHours(times []time.Time, remainder int) error {
	tokyo := time.FixedZone("Tokyo", 9*60*60)

	for _, scheduled := range times {
		if hour := scheduled.In(tokyo).Hour(); hour%2 != remainder {
			return fmt.Errorf("a task was done at the hour %d in Tokyo, which is not in its schedule", hour)
		}
	}

	return nil
}
