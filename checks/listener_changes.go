package checks

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

func listenerChanges() []Check {
	return slices.Concat(
		onEachDatabaseWithNotes(Check{
			Says:  "refuses to migrate while a job waits for a listener that the program has no more, and names it",
			Rules: []string{"F25"}, Step: 8,
		}, refusesToForgetAJob),
		[]Check{
			{Says: "leaves in the queue a job that this version of the program does not know, and shows it",
				Rules: []string{"F20"}, Step: 8, Run: onNoteWitness(leavesUnknownJobs)},
			{Says: "gives a new listener only the events that come after it",
				Rules: []string{"F27"}, Step: 8, Run: onNoteWitness(givesNoPastEvent)},
		},
	)
}

// withoutStatistics gives the version of the witness that has no domain `Statistics`, on the same database.
func (s noteServer) withoutStatistics() project {
	version := s.project
	version.program.Directory = filepath.Join(version.program.Directory, "without-statistics")

	return version
}

func leavesUnknownJobs(ctx context.Context, server noteServer) error {
	without := server.withoutStatistics()

	order, err := server.placeOrder(ctx, "first")
	if err != nil {
		return err
	}

	err = without.whileWorkerRuns(ctx, func() error {
		printErr := server.waitUntilPrinted(ctx, order, "first")

		time.Sleep(quietTime)

		return errors.Join(printErr, server.hasCounted(ctx, order, 0), without.showsJobsOf(ctx, "CountNote"))
	})
	if err != nil {
		return err
	}

	return server.whileWorkerRuns(ctx, func() error { return server.waitUntilCounted(ctx, order, 1) })
}

func refusesToForgetAJob(ctx context.Context, server noteServer) error {
	without := server.withoutStatistics()

	order, err := server.placeOrder(ctx, "first")

	err = errors.Join(
		err,
		without.refuses(ctx, "CountNote", program.Migrate),
		server.succeeds(ctx, program.Migrate),
		server.whileWorkerRuns(ctx, func() error { return server.waitUntilCounted(ctx, order, 1) }),
	)
	if err != nil {
		return err
	}

	return without.succeeds(ctx, program.Migrate)
}

func givesNoPastEvent(ctx context.Context, server noteServer) error {
	without := server.withoutStatistics()

	return without.withServer(ctx, nil, func(ctx context.Context, before projectServer) error {
		order, err := noteServer{without, api.Client{Address: before.process.Address}}.placeOrder(ctx, "past")
		if err != nil {
			return err
		}

		return server.whileWorkerRuns(ctx, func() error {
			err := errors.Join(
				server.waitUntilPrinted(ctx, order, "past"),
				server.addNote(ctx, order, "new"),
				server.waitUntilPrinted(ctx, order, "past,new"),
				server.waitUntilCounted(ctx, order, 1),
			)

			time.Sleep(quietTime)

			return errors.Join(err, server.hasCounted(ctx, order, 1))
		})
	})
}
