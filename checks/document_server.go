package checks

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

const (
	documents = "/v1/documents"
	archives  = "/v1/archives"
	reports   = "/v1/reports"

	outcomeDone    = "done"
	outcomeRefused = "refused"
	outcomeFailed  = "failed"
	outcomeSlow    = "slow"

	// storageLimit is far above what it takes to store or erase a file: the rules say "at once".
	storageLimit = 5 * time.Second
)

// documentServer is a running server of the witness `files`.
type documentServer struct {
	projectServer
}

// documentOwner is a signed in user who sends files.
type documentOwner struct {
	user
}

type documentView struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
	Size int    `json:"size"`
}

func withDocumentServer(run func(context.Context, documentServer) error) func(context.Context, project) error {
	return func(ctx context.Context, own project) error {
		settings := program.Settings{"IDEMPOTENCY_STORE": "database"}

		return own.withServer(ctx, settings, func(ctx context.Context, server projectServer) error {
			return run(ctx, documentServer{server})
		})
	}
}

func onFileWitness(run func(context.Context, Witness) error) func(context.Context, Witness) error {
	return onWitnessIn("files", run)
}

func onDocumentServer(run func(context.Context, documentServer) error) func(context.Context, Witness) error {
	return onFileWitness(onSQLiteProject(withDocumentServer(run)))
}

// onDocumentOwner gives a check its own server on a SQLite file, and a user of it.
func onDocumentOwner(
	run func(context.Context, documentServer, documentOwner) error,
) func(context.Context, Witness) error {
	return onDocumentServer(withDocumentOwner(run))
}

func withDocumentOwner(
	run func(context.Context, documentServer, documentOwner) error,
) func(context.Context, documentServer) error {
	return func(ctx context.Context, server documentServer) error {
		owner, err := server.signIn(ctx, "ada")
		if err != nil {
			return err
		}

		return run(ctx, server, owner)
	}
}

func onEachDatabaseWithDocuments(
	check Check, run func(context.Context, documentServer, documentOwner) error,
) []Check {
	return eachOn(onFileWitness, onEachDatabase(check, withDocumentServer(withDocumentOwner(run))))
}

func (s documentServer) signIn(ctx context.Context, userID string) (documentOwner, error) {
	client := user{client: s.client}
	signedIn, err := client.withTokenOf(s.client.Post(ctx, sessions, "{"+field("userId", userID)+"}"))

	return documentOwner{signedIn}, err
}

// upload sends a file to an address, with the outcome that the action must have.
func (o documentOwner) upload(ctx context.Context, address string, file sentFile, outcome string) api.Answer {
	request, err := o.uploadRequest(address, file, outcome)
	if err != nil {
		return api.Failed(err)
	}

	return o.client.Send(ctx, request)
}

func (o documentOwner) uploadRequest(address string, file sentFile, outcome string) (api.Request, error) {
	sent, err := file.formWith(outcome)
	headers := o.authorization()
	headers["Content-Type"] = sent.contentType

	return api.Request{Method: http.MethodPost, Path: address, Body: sent.body, Headers: headers}, err
}

// createDocument gives the address of a new document that keeps this file.
func (o documentOwner) createDocument(ctx context.Context, file sentFile) (string, error) {
	var created documentView

	err := o.upload(ctx, documents, file, outcomeDone).Read(http.StatusCreated, &created)

	return documents + "/" + created.ID, err
}

func (o documentOwner) postOutcome(ctx context.Context, address, outcome string) api.Answer {
	return o.send(ctx, http.MethodPost, address, "{"+field("outcome", outcome)+"}")
}

func (o documentOwner) download(ctx context.Context, document string) api.Answer {
	return o.send(ctx, http.MethodGet, document+"/file", "")
}

// receives checks that a document gives this file to its owner.
func (o documentOwner) receives(ctx context.Context, document string, file sentFile) error {
	return file.isIn(o.download(ctx, document))
}

// isIn checks that an answer is this file.
func (f sentFile) isIn(answer api.Answer) error {
	err := answer.Is(http.StatusOK)
	if err == nil && answer.Body != f.content {
		err = answer.Wrong("the content is not the one of the file")
	}

	return err
}

// storageFolder is where a project keeps its files without any setting.
func (p project) storageFolder() string {
	return filepath.Join(p.program.Directory, "data", "files")
}

// storedPaths gives the files of the disk that hold this text, from the folder of the storage. The folder comes with
// the first file.
func (p project) storedPaths(text string) ([]string, error) {
	var found []string

	folder := os.DirFS(p.storageFolder())

	err := fs.WalkDir(folder, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return ignoreMissing(err)
		}

		content, err := fs.ReadFile(folder, path)
		if strings.Contains(string(content), text) {
			found = append(found, path)
		}

		return ignoreMissing(err)
	})

	return found, err
}

// ignoreMissing accepts a file that is erased while the folder is read.
func ignoreMissing(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}

	return err
}

func (p project) stores(file sentFile) error {
	found, err := p.storedPaths(file.content)
	if err == nil && len(found) != 1 {
		err = fmt.Errorf("the disk holds %d files with the content of the file %q, expected 1", len(found), file.name)
	}

	return err
}

// erases waits a few seconds until the disk holds nothing of this file.
func (p project) erases(ctx context.Context, file sentFile) error {
	return askWithin(ctx, storageLimit, func() error { return p.holdsNothingOf(file) })
}

// workerErases starts the worker and waits: no rule says how often it looks.
func (p project) workerErases(ctx context.Context, file sentFile) error {
	return p.whileWorkerRuns(ctx, func() error {
		return askUntilRight(ctx, func() error { return p.holdsNothingOf(file) })
	})
}

func (p project) holdsNothingOf(file sentFile) error {
	found, err := p.storedPaths(file.mark)
	if err == nil && len(found) > 0 {
		err = fmt.Errorf("the disk still holds a file that nobody keeps: %q", found)
	}

	return err
}
