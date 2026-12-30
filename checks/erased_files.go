package checks

import (
	"context"
	"errors"
	"mime"
	"net/http"
	"slices"

	"github.com/orbelhq/conformance/api"
)

func erasedFiles() []Check {
	return slices.Concat(
		onEachDatabaseWithDocuments(
			Check{Says: "erases the file of an action that refuses or fails", Rules: []string{"B6"}, Step: 10},
			erasesTheFileOfARefusedAction,
		),
		onEachDatabaseWithDocuments(
			Check{Says: "erases a file that another one replaces", Rules: []string{"B6"}, Step: 10},
			erasesAReplacedFile,
		),
		onEachDatabaseWithDocuments(
			Check{Says: "erases a removed file once the action succeeds", Rules: []string{"B10"}, Step: 10},
			erasesARemovedFile,
		),
		onEachDatabaseWithDocuments(
			Check{Says: "stores a file that the project makes, unless the action refuses or fails",
				Rules: []string{"B41", "B6"}, Step: 10},
			storesAReport,
		),
		[]Check{
			{Says: "erases the file of an aggregate that is removed",
				Rules: []string{"B6"}, Step: 10, Run: onDocumentOwner(erasesTheFileOfARemovedDocument)},
			{Says: "refuses to give the file of an aggregate to another one",
				Rules: []string{"B6"}, Step: 10, Run: onDocumentOwner(refusesASharedFile)},
			{Says: "stores one file when a request comes twice with the same key",
				Rules: []string{"B6"}, Step: 10, Run: onDocumentOwner(storesARepeatedFileOnce)},
		},
	)
}

func erasesTheFileOfARefusedAction(ctx context.Context, server documentServer, owner documentOwner) error {
	refusedFile, failedFile := newPDF(), newPDF()

	return errors.Join(
		owner.upload(ctx, documents, refusedFile, outcomeRefused).
			RefusesWith(http.StatusConflict, "document_refused"),
		server.erases(ctx, refusedFile),
		owner.upload(ctx, documents, failedFile, outcomeFailed).Is(http.StatusInternalServerError),
		server.erases(ctx, failedFile),
	)
}

func erasesAReplacedFile(ctx context.Context, server documentServer, owner documentOwner) error {
	first, refusedFile, second := newPDF(), newPDF(), newPNG()

	document, err := owner.createDocument(ctx, first)
	if err != nil {
		return err
	}

	replacement := document + "/replace-file"

	return errors.Join(
		owner.upload(ctx, replacement, refusedFile, outcomeRefused).
			RefusesWith(http.StatusConflict, "document_refused"),
		server.erases(ctx, refusedFile),
		owner.receives(ctx, document, first),
		owner.upload(ctx, replacement, second, outcomeDone).Is(http.StatusNoContent),
		server.erases(ctx, first),
		owner.receives(ctx, document, second),
	)
}

func erasesARemovedFile(ctx context.Context, server documentServer, owner documentOwner) error {
	document, err := server.erasesOnceTheActionSucceeds(ctx, owner, "/remove-file")

	return errors.Join(err, owner.download(ctx, document).RefusesWith(http.StatusNotFound, "file_not_found"))
}

func erasesTheFileOfARemovedDocument(ctx context.Context, server documentServer, owner documentOwner) error {
	_, err := server.erasesOnceTheActionSucceeds(ctx, owner, "/remove")

	return err
}

// erasesOnceTheActionSucceeds removes two files, and the first removal is refused. When the worker has erased the
// second file, it has seen the first one too. It gives the address of the second document.
func (s documentServer) erasesOnceTheActionSucceeds(
	ctx context.Context, owner documentOwner, action string,
) (string, error) {
	kept, removed := newPDF(), newPDF()
	first, firstErr := owner.createDocument(ctx, kept)
	second, secondErr := owner.createDocument(ctx, removed)

	return second, errors.Join(
		firstErr,
		secondErr,
		owner.postOutcome(ctx, first+action, outcomeRefused).RefusesWith(http.StatusConflict, "document_refused"),
		owner.postOutcome(ctx, second+action, outcomeDone).Is(http.StatusNoContent),
		s.workerErases(ctx, removed),
		owner.receives(ctx, first, kept),
	)
}

// refusesASharedFile accepts any refusal: the rules give no code for this mistake of a project.
func refusesASharedFile(ctx context.Context, _ documentServer, owner documentOwner) error {
	file := newPDF()

	document, err := owner.createDocument(ctx, file)
	if err != nil {
		return err
	}

	shared := owner.postOutcome(ctx, document+"/share-file", outcomeDone)

	problem, err := shared.Problem(shared.Status)
	if slices.Contains([]string{"route_not_found", "unauthenticated", "unsupported_media_type"}, problem.Code) {
		err = errors.Join(err, shared.Wrong("the action did not run"))
	}

	return errors.Join(err, owner.receives(ctx, document, file))
}

func storesAReport(ctx context.Context, server documentServer, owner documentOwner) error {
	report, refusedReport, failedReport := newReport(), newReport(), newReport()

	var created documentView

	err := owner.addReport(ctx, report, outcomeDone).Read(http.StatusCreated, &created)
	if err != nil {
		return err
	}

	document := documents + "/" + created.ID

	return errors.Join(
		server.stores(ctx, report),
		owner.receives(ctx, document, report),
		hasMediaType(owner.download(ctx, document), report.mediaType),
		owner.addReport(ctx, refusedReport, outcomeRefused).RefusesWith(http.StatusConflict, "document_refused"),
		server.erases(ctx, refusedReport),
		owner.addReport(ctx, failedReport, outcomeFailed).Is(http.StatusInternalServerError),
		server.erases(ctx, failedReport),
	)
}

// hasMediaType accepts a parameter, such as the charset of a text.
func hasMediaType(answer api.Answer, expected string) error {
	given, _, err := mime.ParseMediaType(answer.Headers.Get("Content-Type"))
	if err != nil || given != expected {
		return answer.Wrong("the type of the file is %q, expected %q", given, expected)
	}

	return nil
}

// newReport is the file that the project makes itself.
func newReport() sentFile {
	return newFile("text/csv", "day,total\n").named("report.csv")
}

func (o documentOwner) addReport(ctx context.Context, report sentFile, outcome string) api.Answer {
	return o.send(ctx, http.MethodPost, reports, "{"+field("content", report.content)+","+field("outcome", outcome)+"}")
}

func storesARepeatedFileOnce(ctx context.Context, server documentServer, owner documentOwner) error {
	file, otherFile, key := newPDF(), newPDF(), newIdempotencyKey()

	request, err := owner.uploadRequest(documents, file, outcomeDone)
	other, otherErr := owner.uploadRequest(documents, otherFile, outcomeDone)

	if err = errors.Join(err, otherErr); err != nil {
		return err
	}

	request.Headers["Idempotency-Key"], other.Headers["Idempotency-Key"] = key, key

	first, second := owner.client.Send(ctx, request), owner.client.Send(ctx, request)
	if second.Body != first.Body {
		err = second.Wrong("the first answer was %s", first.Body)
	}

	return errors.Join(
		first.Is(http.StatusCreated),
		second.Is(http.StatusCreated),
		err,
		askWithin(ctx, storageLimit, func() error { return server.stores(ctx, file) }),
		owner.client.Send(ctx, other).RefusesWith(http.StatusUnprocessableEntity, "idempotency_key_reused"),
		server.erases(ctx, otherFile),
	)
}
