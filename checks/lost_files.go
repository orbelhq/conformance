package checks

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path"
	"slices"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

// twoCleanings is enough to wait twice for the cleaning of the core, which comes every minute.
const twoCleanings = 4 * time.Minute

// lostFiles checks what a killed server leaves: a file that no action kept, because its transaction never ended.
func lostFiles() []Check {
	return eachOn(onFileWitness, slices.Concat(
		onEachDatabase(
			Check{Says: "erases after 24 hours a file that arrived when the server was killed",
				Rules: []string{"B6", "P21"}, Step: 10, Limit: twoCleanings},
			onDisk(erasesALostFile(newPDF(), uploadToSlowAction)),
		),
		onEachDatabase(
			Check{Says: "erases after 24 hours a file that the project made when the server was killed",
				Rules: []string{"B41", "B6", "P21"}, Step: 10, Limit: twoCleanings},
			onDisk(erasesALostFile(newReport(), addReportToSlowAction)),
		),
	))
}

func uploadToSlowAction(ctx context.Context, owner documentOwner, file sentFile) api.Answer {
	return owner.upload(ctx, documents, file, outcomeSlow)
}

func addReportToSlowAction(ctx context.Context, owner documentOwner, file sentFile) api.Answer {
	return owner.addReport(ctx, file, outcomeSlow)
}

// erasesALostFile kills the server while an action runs, then moves the past 23 hours back, twice: the lost file goes
// away the second time only. The worker has looked once it has erased the file that an action removed.
func erasesALostFile(
	lost sentFile, send func(context.Context, documentOwner, sentFile) api.Answer,
) func(context.Context, documentProject) error {
	return func(ctx context.Context, own documentProject) error {
		kept, keptReport, removed := newPDF(), newReport(), newPDF()

		err := withDocumentServer(withDocumentOwner(
			func(ctx context.Context, server documentServer, owner documentOwner) error {
				_, keptErr := owner.createDocument(ctx, kept)
				document, err := owner.createDocument(ctx, removed)

				return errors.Join(
					keptErr,
					err,
					owner.postOutcome(ctx, document+"/remove-file", outcomeDone).Is(http.StatusNoContent),
					owner.addReport(ctx, keptReport, outcomeDone).Is(http.StatusCreated),
					server.killDuring(ctx, func() api.Answer { return send(ctx, owner, lost) }, lost),
				)
			},
		))(ctx, own)
		if err != nil {
			return err
		}

		return errors.Join(
			own.ageFiles(ctx, "20990101_000001_age_files.sql"),
			own.workerErases(ctx, removed),
			own.stores(ctx, lost),
			own.ageFiles(ctx, "20990101_000002_age_files.sql"),
			own.workerErases(ctx, lost),
			own.stores(ctx, kept),
			own.stores(ctx, keptReport),
		)
	}
}

// killDuring kills the server a moment after the file is stored: the action, which is slow, then runs.
func (s documentServer) killDuring(ctx context.Context, send func() api.Answer, file sentFile) error {
	answered := make(chan api.Answer, 1)

	go func() {
		answered <- send()
	}()

	err := askWithin(ctx, storageLimit, func() error { return s.stores(ctx, file) })

	time.Sleep(receptionTime)

	err = errors.Join(err, s.process.Kill())
	if answer := <-answered; answer.Failure() == nil {
		err = errors.Join(err, answer.Wrong("the answer came before the server was killed: %d", answer.Status))
	}

	return err
}

// ageFiles runs a file of SQL of the witness as a migration: the program knows how to reach its database.
func (p project) ageFiles(ctx context.Context, migration string) error {
	sql, err := fs.ReadFile(os.DirFS(p.program.Directory), path.Join("ages", p.databaseFolder(), "files.sql"))
	if err != nil {
		return err
	}

	return errors.Join(p.writeApproved(migration, string(sql)), p.succeeds(ctx, program.Migrate))
}
