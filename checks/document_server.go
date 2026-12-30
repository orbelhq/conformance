package checks

import (
	"context"
	"net/http"
	"path/filepath"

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
)

// documentProject is a copy of the witness `files`, and the place where it keeps the files.
type documentProject struct {
	project
	fileStorage
}

// documentServer is a running server of the witness `files`.
type documentServer struct {
	documentProject

	process *program.Server
	client  api.Client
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

// onDisk gives a check the project with the files on its disk, as it is without any setting.
func onDisk(run func(context.Context, documentProject) error) func(context.Context, project) error {
	return func(ctx context.Context, own project) error {
		return run(ctx, documentProject{own, diskStorage(filepath.Join(own.program.Directory, "data", "files"))})
	}
}

func withDocumentServer(
	run func(context.Context, documentServer) error,
) func(context.Context, documentProject) error {
	return func(ctx context.Context, own documentProject) error {
		settings := program.Settings{"IDEMPOTENCY_STORE": "database"}

		return own.withServer(ctx, settings, func(ctx context.Context, server projectServer) error {
			return run(ctx, documentServer{own, server.process, server.client})
		})
	}
}

func onFileWitness(run func(context.Context, Witness) error) func(context.Context, Witness) error {
	return onWitnessIn("files", run)
}

func onDocumentServer(run func(context.Context, documentServer) error) func(context.Context, Witness) error {
	return onFileWitness(onSQLiteProject(onDisk(withDocumentServer(run))))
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
	return eachOn(onFileWitness, onEachDatabase(check, onDisk(withDocumentServer(withDocumentOwner(run)))))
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
	return o.createDocumentWith(ctx, documents, file)
}

// createDocumentWith sends the file to one of the addresses that create a document.
func (o documentOwner) createDocumentWith(ctx context.Context, address string, file sentFile) (string, error) {
	var created documentView

	err := o.upload(ctx, address, file, outcomeDone).Read(http.StatusCreated, &created)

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
