package checks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/program"
)

const (
	// bulkyNote takes 4 seconds to archive, and writes the event `archive.busy` before.
	bulkyNote        = "bulky"
	archiveBusyEvent = "archive.busy"
	// archivesAtOnce is how many notes the witness archives at the same time, at most.
	archivesAtOnce = 3
)

func sharedPlaces() []Check {
	return []Check{
		{Says: "does the quick jobs of a listener while a long queue of slow ones waits",
			Rules: []string{"F18"}, Step: 8, Run: onPostgreSQLNotes(keepsPlacesForQuickJobs)},
		{Says: "does no more jobs of a listener at once than its limit, on all the workers",
			Rules: []string{"F18"}, Step: 8, Run: onPostgreSQLNotes(limitsJobsAtOnce)},
	}
}

func onPostgreSQLNotes(run func(context.Context, noteServer) error) func(context.Context, Witness) error {
	return onWitnessInJobs(onProjectWithDatabase(databases.PostgreSQL(postgreSQL), onNoteProject(run)))
}

func (s noteServer) placeOrders(ctx context.Context, count int, note string) ([]string, error) {
	var (
		placed   []string
		failures []error
	)

	for range count {
		order, err := s.placeOrder(ctx, note)
		placed, failures = append(placed, order), append(failures, err)
	}

	return placed, errors.Join(failures...)
}

// keepsPlacesForQuickJobs looks at how many slow texts were printed when the last note is counted. A worker that gives
// them all its places counts a note only when one of them ends.
func keepsPlacesForQuickJobs(ctx context.Context, server noteServer) error {
	placed, err := server.placeOrders(ctx, 100, slowNote)
	if err != nil {
		return err
	}

	return server.whilePrinterWorks(ctx, func(*program.Server) error {
		for _, order := range placed {
			if err := server.waitUntilCounted(ctx, order, 1); err != nil {
				return err
			}
		}

		printed := 0

		for _, order := range placed {
			page, err := server.readPage(ctx, order)
			if err != nil {
				return err
			}

			if page.Texts != "" {
				printed++
			}
		}

		if printed > len(placed)/2 {
			return fmt.Errorf("%d slow texts of %d were printed before the quick jobs were done", printed, len(placed))
		}

		return nil
	})
}

func limitsJobsAtOnce(ctx context.Context, server noteServer) error {
	const noteCount = 12

	if _, err := server.placeOrders(ctx, noteCount, bulkyNote); err != nil {
		return err
	}

	return server.whileTwoWorkersRun(ctx, func(workers ...*program.Server) error {
		var starts []time.Time

		err := askUntilRight(ctx, func() error {
			starts = timesOfEvent(workers, archiveBusyEvent)
			if len(starts) < noteCount {
				return fmt.Errorf("%d notes began to be archived, expected %d", len(starts), noteCount)
			}

			return nil
		})
		if err != nil {
			return err
		}

		return checkArchivesAtOnce(starts)
	})
}

// checkArchivesAtOnce looks at each start and the one that comes as many places later: the first must be over.
func checkArchivesAtOnce(starts []time.Time) error {
	for number := range len(starts) - archivesAtOnce {
		if apart := starts[number+archivesAtOnce].Sub(starts[number]); apart < 3500*time.Millisecond {
			return fmt.Errorf("%d notes were archived at once, expected %d at most", archivesAtOnce+1, archivesAtOnce)
		}
	}

	return nil
}

// timesOfEvent gives when the workers wrote this event, the oldest first.
func timesOfEvent(workers []*program.Server, name string) []time.Time {
	var times []time.Time

	for _, text := range logsOf(workers) {
		var line struct {
			Timestamp time.Time `json:"timestamp"`
			Event     string    `json:"event.name"`
		}

		if json.Unmarshal([]byte(text), &line) == nil && line.Event == name {
			times = append(times, line.Timestamp)
		}
	}

	slices.SortFunc(times, time.Time.Compare)

	return times
}
