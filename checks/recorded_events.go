package checks

import (
	"context"
	"errors"
	"net/http"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/databases"
)

func recordedEvents() []Check {
	return []Check{
		{Says: "keeps nothing of a change when its event cannot be recorded",
			Rules: []string{"P7"}, Step: 8, Run: onWitnessInJobs(onPostgreSQLProject(keepsNoChangeWithoutItsEvent))},
	}
}

func keepsNoChangeWithoutItsEvent(ctx context.Context, own project, database *databases.Database) error {
	return onNoteProject(func(ctx context.Context, server noteServer) error {
		order, err := server.placeOrder(ctx)
		if err != nil {
			return err
		}

		_, hideErr := database.Run(ctx, "ALTER TABLE background_jobs RENAME TO hidden_jobs")
		refusal := server.sendNote(ctx, order, "lost")
		_, showErr := database.Run(ctx, "ALTER TABLE hidden_jobs RENAME TO background_jobs")

		return errors.Join(
			hideErr, showErr,
			isServerFailure(refusal),
			server.hasNoteCount(ctx, order, 0),
			server.addNote(ctx, order, "kept"),
			server.hasNoteCount(ctx, order, 1),
			server.whileWorkerRuns(ctx, func() error { return server.waitUntilPrinted(ctx, order, "kept") }),
		)
	})(ctx, own)
}

func isServerFailure(answer api.Answer) error {
	if answer.Failure() == nil && answer.Status < http.StatusInternalServerError {
		return answer.Wrong("the status is %d, and the event could not be recorded", answer.Status)
	}

	return answer.Failure()
}
