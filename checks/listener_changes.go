package checks

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

func listenerChanges() []Check {
	return slices.Concat(
		onEachDatabaseWithNotes(Check{
			Says:  "refuses to migrate while a job, waiting or set aside, has no listener any more, and names it",
			Rules: []string{"F25"}, Step: 8,
		}, protectsUnfinishedJobs("without-printing")),
		onEachDatabaseWithNotes(Check{
			Says:  "refuses to migrate while a job, waiting or set aside, cannot be read any more, and names it",
			Rules: []string{"F25"}, Step: 8,
		}, protectsUnfinishedJobs("with-note-language")),
		[]Check{
			{Says: "leaves in the queue a job that this version of the program does not know, and shows it",
				Rules: []string{"F20"}, Step: 8, Run: onNoteWitness(leavesUnknownJobs)},
			{Says: "gives a new listener only the events that come after it",
				Rules: []string{"F27"}, Step: 8, Run: onNoteWitness(givesNoPastEvent)},
		},
	)
}

// otherVersion copies another version of the witness beside this one, for the same database.
func (s noteServer) otherVersion(folder string) (project, error) {
	version, other := s.project, s.original
	other.Directory = filepath.Join(other.Directory, folder)

	copied, err := other.Copy(filepath.Join(filepath.Dir(s.program.Directory), folder))
	version.program = copied

	return version, err
}

// migratedNoteCount is the number of notes that every order has once the migration of the later version is applied.
const migratedNoteCount = 100

// protectsUnfinishedJobs asks a version that cannot do the job of `PrintNote` to migrate: while this job waits, then
// while it is set aside, and at last when it is done.
func protectsUnfinishedJobs(folder string) func(context.Context, noteServer) error {
	return func(ctx context.Context, server noteServer) error {
		later, err := server.otherVersion(folder)
		if err != nil {
			return err
		}

		migration := fmt.Sprintf("UPDATE orders SET note_count = %d;\n", migratedNoteCount)

		order, err := server.placeOrder(ctx, fragileNote)

		err = errors.Join(
			err,
			later.refuses(ctx, "PrintNote", program.Migrate),
			later.writeApproved("20990101_000000_change_orders.sql", migration),
			server.refusesToMigrate(ctx, later, order),
			server.succeeds(ctx, program.Migrate),
			server.setsThePrintingAside(ctx, order),
			server.refusesToMigrate(ctx, later, order),
			server.changePrinter(ctx, printerReady),
			server.succeeds(ctx, program.RetryJobs),
			server.whileWorkerRuns(ctx, func() error { return server.waitUntilPrinted(ctx, order, fragileNote) }),
		)
		if err != nil {
			return err
		}

		return errors.Join(later.succeeds(ctx, program.Migrate), server.hasNoteCount(ctx, order, migratedNoteCount))
	}
}

// refusesToMigrate checks that the later version refuses to migrate because of the only note of this order, and that it
// applied nothing.
func (s noteServer) refusesToMigrate(ctx context.Context, later project, order string) error {
	return errors.Join(later.refuses(ctx, "PrintNote", program.Migrate), s.hasNoteCount(ctx, order, 1))
}

func (s noteServer) setsThePrintingAside(ctx context.Context, order string) error {
	err := s.changePrinter(ctx, printerLocked)
	if err != nil {
		return err
	}

	return s.whileWorkerRuns(ctx, func() error {
		err := s.waitUntilCounted(ctx, order, 1)

		// The worker can count the note before it tries to print it.
		time.Sleep(quietTime)

		return err
	})
}

func leavesUnknownJobs(ctx context.Context, server noteServer) error {
	without, copyErr := server.otherVersion("without-statistics")

	order, err := server.placeOrder(ctx, "first")
	if err = errors.Join(copyErr, err); err != nil {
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

func givesNoPastEvent(ctx context.Context, server noteServer) error {
	without, err := server.otherVersion("without-statistics")
	if err != nil {
		return err
	}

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
