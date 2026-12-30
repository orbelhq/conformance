package checks

import (
	"context"
	"errors"
	"time"
)

// timeToFail is longer than the delay of 2 seconds of `jobs/delayed-printing`.
const timeToFail = 5 * time.Second

func unorderedJobs() []Check {
	return []Check{
		{Says: "does the next events of the same thing while a listener without order fails",
			Rules: []string{"F24"}, Step: 8, Run: onNoteWitnessIn("jobs/in-any-order", printsTheNextNoteFirst)},
		{Says: "keeps no order between the jobs that wait for a delay",
			Rules: []string{"F24"}, Step: 8, Run: onNoteWitnessIn("jobs/delayed-printing", printsTheNextNoteFirst)},
	}
}

// printsTheNextNoteFirst adds the next note once the first one had the time to fail, even after its delay. The first
// one fails until the next one is printed.
func printsTheNextNoteFirst(ctx context.Context, server noteServer) error {
	jamErr := server.changePrinter(ctx, printerJammed)
	order, err := server.placeOrder(ctx, fragileNote)

	if err = errors.Join(jamErr, err); err != nil {
		return err
	}

	return server.whileWorkerRuns(ctx, func() error {
		return errors.Join(
			sleep(ctx, timeToFail),
			server.addNote(ctx, order, "next"),
			server.waitUntilPrinted(ctx, order, "next"),
			server.changePrinter(ctx, printerReady),
			server.waitUntilPrinted(ctx, order, "next,"+fragileNote),
		)
	})
}
