package checks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/orbelhq/conformance/program"
)

const (
	meterStates = "/v1/meter-states"

	// These are states of the meter `main`. A slow one takes 90 seconds, more than the minute between two readings.
	meterReady  = "ready"
	meterSlow   = "slow"
	meterBroken = "broken"

	// The witness writes these events in the logs, before a slow reading and before a failure.
	meterBusyEvent   = "meter.busy"
	meterBrokenEvent = "meter.broken"
)

// scheduleServer is a server of the witness that acts at fixed times. Its worker starts when a check asks.
type scheduleServer struct {
	projectServer
}

type meterReading struct {
	Meter        string    `json:"meter"`
	ScheduledFor time.Time `json:"scheduledFor"`
	CallerID     string    `json:"callerId"`
}

func onScheduleProject(run func(context.Context, scheduleServer) error) func(context.Context, project) error {
	return func(ctx context.Context, own project) error {
		return own.withServer(ctx, nil, func(ctx context.Context, server projectServer) error {
			return run(ctx, scheduleServer{server})
		})
	}
}

func onWitnessInSchedules(run func(context.Context, Witness) error) func(context.Context, Witness) error {
	return onWitnessIn("schedules", run)
}

func onScheduleWitness(run func(context.Context, scheduleServer) error) func(context.Context, Witness) error {
	return onWitnessInSchedules(onSQLiteProject(onScheduleProject(run)))
}

func (s scheduleServer) changeMeter(ctx context.Context, state string) error {
	return s.client.Post(ctx, meterStates, "{"+field("state", state)+"}").Is(http.StatusNoContent)
}

func (s scheduleServer) listReadings(ctx context.Context) ([]meterReading, error) {
	var page struct {
		Items []meterReading `json:"items"`
	}

	err := s.client.Get(ctx, "/v1/readings?limit=100").Read(http.StatusOK, &page)

	return page.Items, err
}

// scheduledTimesOf gives the scheduled time of each reading of these meters, the oldest first.
func (s scheduleServer) scheduledTimesOf(ctx context.Context, meters ...string) ([]time.Time, error) {
	readings, err := s.listReadings(ctx)

	var times []time.Time

	for _, reading := range readings {
		if slices.Contains(meters, reading.Meter) {
			times = append(times, reading.ScheduledFor)
		}
	}

	slices.SortFunc(times, time.Time.Compare)

	return times, err
}

// waitForReadings waits until these meters have this number of readings, or more.
func (s scheduleServer) waitForReadings(ctx context.Context, count int, meters ...string) ([]time.Time, error) {
	var times []time.Time

	err := askWithin(ctx, time.Duration(count+1)*time.Minute, func() error {
		var err error

		times, err = s.scheduledTimesOf(ctx, meters...)
		if err == nil && len(times) < count {
			err = fmt.Errorf("the meters %v have %d readings, expected %d", meters, len(times), count)
		}

		return err
	})

	return times, err
}

// waitForEvent waits until one of the workers writes this event.
func waitForEvent(ctx context.Context, name string, workers ...*program.Server) error {
	return askWithin(ctx, 2*time.Minute, func() error {
		if countEventsOf(workers, name) == 0 {
			return errors.New("no worker wrote the event " + name)
		}

		return nil
	})
}

func countEventsOf(workers []*program.Server, name string) int {
	count := 0
	for _, worker := range workers {
		count += countEvents(worker, name)
	}

	return count
}

func logsOf(workers []*program.Server) []string {
	var lines []string
	for _, worker := range workers {
		lines = append(lines, worker.Output.Logs()...)
	}

	return lines
}

// saysThatItSkips looks for the line of a time that was skipped, with the name of its task.
func saysThatItSkips(workers []*program.Server, task string) bool {
	return slices.ContainsFunc(logsOf(workers), func(text string) bool {
		var line program.Line

		err := json.Unmarshal([]byte(text), &line)

		return err == nil && line.Is("schedule.skipped", "warn") && strings.Contains(text, task)
	})
}

// whileTwoWorkersRun starts two workers for the time of a check.
func (p project) whileTwoWorkersRun(ctx context.Context, run func(workers ...*program.Server) error) error {
	return p.whileRuns(ctx, program.Work, func(first *program.Server) error {
		return p.whileRuns(ctx, program.Work, func(second *program.Server) error { return run(first, second) })
	})
}
