package checks

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/orbelhq/conformance/program"
)

// onEvenMinutes is the version of the witness that reads the meter every two minutes of the clock.
const onEvenMinutes = "on-even-minutes"

// updateWatch is how long a check looks at both versions. The older one leaves the task for five minutes.
const updateWatch = 4 * time.Minute

// scheduleUpdates runs two versions of a project together, as a server does while it changes its program.
func scheduleUpdates() []Check {
	return []Check{
		{Says: "follows the schedule of the version that started last, when it asks for a task less often",
			Rules: []string{"F13"}, Step: 8, Limit: scheduleCheckLimit, Run: onScheduleWitness(followsTheRarerSchedule)},
		{Says: "follows the schedule of the version that started last, when it asks for a task more often",
			Rules: []string{"F13"}, Step: 8, Limit: scheduleCheckLimit, Run: onScheduleWitness(followsTheCloserSchedule)},
	}
}

func followsTheRarerSchedule(ctx context.Context, server scheduleServer) error {
	rarer, err := server.otherVersion(onEvenMinutes)
	if err != nil {
		return err
	}

	return server.whileAnUpdateRuns(ctx, scheduleUpdate{server.project, rarer}, func(times []time.Time) error {
		for _, scheduled := range times {
			if !isWithinOneSecond(scheduled.Sub(scheduled.Round(2*time.Minute)), 0) {
				return fmt.Errorf("a reading came at %s, which only the older version asks for: %v", scheduled, times)
			}
		}

		return nil
	})
}

func followsTheCloserSchedule(ctx context.Context, server scheduleServer) error {
	rarer, err := server.otherVersion(onEvenMinutes)
	if err != nil {
		return err
	}

	return server.whileAnUpdateRuns(ctx, scheduleUpdate{rarer, server.project}, func(times []time.Time) error {
		if len(times) < int(updateWatch/time.Minute) {
			return fmt.Errorf("the readings are %v, expected one each minute for %s", times, updateWatch)
		}

		return areAMinuteApart(times)
	})
}

// scheduleUpdate holds two versions of a project, which share their database.
type scheduleUpdate struct {
	older project
	newer project
}

// whileAnUpdateRuns gives the times of the readings that come once both versions run.
func (s scheduleServer) whileAnUpdateRuns(
	ctx context.Context, update scheduleUpdate, check func(times []time.Time) error,
) error {
	return update.older.whileRuns(ctx, program.Work, func(*program.Server) error {
		if err := s.waitForFirstReading(ctx); err != nil {
			return err
		}

		return update.newer.whileRuns(ctx, program.Work, func(*program.Server) error {
			// The newer version starts and takes the task. Then the last reading has the same time to arrive.
			time.Sleep(timeToAct)

			started := time.Now()

			time.Sleep(updateWatch + timeToAct)

			times, err := s.scheduledTimesOf(ctx, "main")
			times = duringTheUpdate(started, times)

			if err == nil && len(times) == 0 {
				err = errors.New("no reading came after the update")
			}

			return errors.Join(err, check(times))
		})
	})
}

// waitForFirstReading leaves more than two minutes to the version that reads the meter on even minutes.
func (s scheduleServer) waitForFirstReading(ctx context.Context) error {
	return askWithin(ctx, 3*time.Minute, func() error {
		times, err := s.scheduledTimesOf(ctx, "main")
		if err == nil && len(times) == 0 {
			err = errors.New("the older version has not read the meter")
		}

		return err
	})
}

func duringTheUpdate(start time.Time, times []time.Time) []time.Time {
	var during []time.Time

	for _, one := range times {
		if one.After(start) && one.Before(start.Add(updateWatch)) {
			during = append(during, one)
		}
	}

	return during
}
