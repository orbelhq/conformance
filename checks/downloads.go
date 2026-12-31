package checks

import (
	"context"
	"errors"
	"mime"
	"net/http"
	"path/filepath"

	"github.com/orbelhq/conformance/api"
)

func downloads() []Check {
	return []Check{
		{Says: "sends a file as a download",
			Rules: []string{"B9"}, Step: 10, Run: onDocumentOwner(sendsADownload)},
		{Says: "sends a file whatever the header `Accept` says",
			Rules: []string{"B9"}, Step: 10, Run: onDocumentOwner(ignoresAcceptForAFile)},
		{Says: "gives and replaces a file only for a caller who has the rights of its route",
			Rules: []string{"B9", "B6"}, Step: 10, Run: onDocumentOwner(sendsAFileOnlyToItsOwner)},
		{Says: "shows the folder of the files at no address",
			Rules: []string{"B9"}, Step: 10, Run: onDocumentOwner(showsNoFolder)},
	}
}

func sendsADownload(ctx context.Context, _ documentServer, owner documentOwner) error {
	file := newPNG().named(punctuatedName)

	document, err := owner.createDocument(ctx, file)

	return errors.Join(err, isDownload(owner.download(ctx, document), file))
}

func ignoresAcceptForAFile(ctx context.Context, _ documentServer, owner documentOwner) error {
	file := newPDF()

	document, documentErr := owner.createDocument(ctx, file)
	picture, pictureErr := owner.publish(ctx, file)

	err := errors.Join(documentErr, pictureErr)
	if err != nil {
		return err
	}

	for _, address := range []string{document + "/file", picture} {
		for _, accepted := range []string{"image/*", "application/json", "text/html", "application/pdf;q=0"} {
			headers := owner.authorization()
			headers["Accept"] = accepted

			answer := owner.client.Send(ctx, api.Request{Method: http.MethodGet, Path: address, Headers: headers})
			err = errors.Join(err, file.isIn(answer))
		}
	}

	return err
}

func isDownload(answer api.Answer, file sentFile) error {
	return errors.Join(
		file.isIn(answer),
		answer.CheckHeader("Content-Type", file.mediaType),
		answer.CheckHeader("X-Content-Type-Options", "nosniff"),
		answer.CheckHeader("Cache-Control", "no-store"),
		isAttachment(answer),
	)
}

func isAttachment(answer api.Answer) error {
	disposition, _, err := mime.ParseMediaType(answer.Headers.Get("Content-Disposition"))
	if err != nil || disposition != "attachment" {
		return answer.Wrong("Content-Disposition does not say attachment: %q", answer.Headers.Get("Content-Disposition"))
	}

	return nil
}

func sendsAFileOnlyToItsOwner(ctx context.Context, server documentServer, owner documentOwner) error {
	document, err := owner.createDocument(ctx, newPDF())
	if err != nil {
		return err
	}

	stranger, err := server.signIn(ctx, "bob")
	refusedFile := newPDF()

	return errors.Join(
		err,
		stranger.download(ctx, document).RefusesWith(http.StatusNotFound, "document_not_found"),
		stranger.upload(ctx, document+"/replace-file", refusedFile, outcomeDone).
			RefusesWith(http.StatusNotFound, "document_not_found"),
		server.erases(ctx, refusedFile),
		isUnauthenticated(server.client.Get(ctx, document+"/file")),
		isUnauthenticated(documentOwner{user{client: server.client}}.upload(ctx, documents, refusedFile, outcomeDone)),
		server.holdsNothingOf(ctx, refusedFile),
	)
}

func showsNoFolder(ctx context.Context, server documentServer, owner documentOwner) error {
	file := newPDF()

	_, err := owner.createDocument(ctx, file)
	if err != nil {
		return err
	}

	paths, err := server.pathsWith(ctx, file.content)
	if err != nil {
		return err
	}

	for _, path := range paths {
		for _, folder := range []string{"/", "/files/", "/data/files/"} {
			answer := owner.send(ctx, http.MethodGet, folder+filepath.ToSlash(path), "")
			err = errors.Join(err, answer.RefusesWith(http.StatusNotFound, "route_not_found"))
		}
	}

	return err
}
