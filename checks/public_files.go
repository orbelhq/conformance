package checks

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/orbelhq/conformance/api"
)

// pictures is the address whose files everybody can read.
const pictures = "/v1/pictures"

func publicFiles() []Check {
	return []Check{
		{Says: "lets a client keep a public file for 5 minutes, and answers 304 when it asks again",
			Rules: []string{"B42"}, Step: 10, Run: onDocumentOwner(cachesAPublicFile)},
		{Says: "gives another `ETag` to another public file, even with the same content",
			Rules: []string{"B42"}, Step: 10, Run: onDocumentOwner(tellsPublicFilesApart)},
		{Says: "shows a public image instead of a download",
			Rules: []string{"B42"}, Step: 10, Run: onDocumentOwner(showsPublicImages)},
		{Says: "sends as a download a public file that is not an image",
			Rules: []string{"B42", "B9"}, Step: 10, Run: onDocumentOwner(downloadsPublicFile(newPDF()))},
		{Says: "sends as a download a public SVG image, which can hold code",
			Rules: []string{"B42", "B9"}, Step: 10, Run: onDocumentOwner(downloadsPublicFile(newSVG()))},
		{Says: "refuses to start with a public route of file that has a guard, which a cache never asks again",
			Rules: []string{"B42"}, Step: 10, Run: onFileWitness(refusesAGuardedPublicFile)},
	}
}

// publish gives the address where everybody can read this file.
func (o documentOwner) publish(ctx context.Context, file sentFile) (string, error) {
	var created documentView

	err := o.upload(ctx, pictures, file, outcomeDone).Read(http.StatusCreated, &created)

	return pictures + "/" + created.ID + "/file", err
}

func cachesAPublicFile(ctx context.Context, server documentServer, owner documentOwner) error {
	file := newPNG()

	address, err := owner.publish(ctx, file)
	if err != nil {
		return err
	}

	first := server.client.Get(ctx, address)
	tag := first.Headers.Get("ETag")

	if err = errors.Join(file.isIn(first), isKeptFiveMinutes(first)); err != nil {
		return err
	}

	askUnless := func(known string) api.Answer {
		return server.client.Send(ctx, api.Request{
			Method: http.MethodGet, Path: address, Headers: map[string]string{"If-None-Match": known},
		})
	}
	again := askUnless(tag)

	err = errors.Join(again.Is(http.StatusNotModified), again.CheckHeader("ETag", tag), isKeptFiveMinutes(again))
	if again.Body != "" {
		err = errors.Join(err, again.Wrong("an answer 304 has no body"))
	}

	return errors.Join(err, file.isIn(askUnless(`"another"`)))
}

func isKeptFiveMinutes(answer api.Answer) error {
	err := answer.CheckHeader("Cache-Control", "public, max-age=300")
	if answer.Headers.Get("ETag") == "" {
		err = errors.Join(err, answer.Wrong("the `ETag` is missing"))
	}

	return err
}

func tellsPublicFilesApart(ctx context.Context, _ documentServer, owner documentOwner) error {
	file := newPNG()
	first, firstErr := owner.readPublished(ctx, file)
	second, secondErr := owner.readPublished(ctx, file)

	err := errors.Join(firstErr, secondErr)
	if tag := second.Headers.Get("ETag"); err == nil && tag == first.Headers.Get("ETag") {
		err = second.Wrong("the `ETag` %s is the one of another file", tag)
	}

	return err
}

// readPublished publishes a file, then reads it without a session.
func (o documentOwner) readPublished(ctx context.Context, file sentFile) (api.Answer, error) {
	address, err := o.publish(ctx, file)
	answer := o.client.Get(ctx, address)

	return answer, errors.Join(
		err,
		file.isIn(answer),
		answer.CheckHeader("Content-Type", file.mediaType),
		answer.CheckHeader("X-Content-Type-Options", "nosniff"),
	)
}

func showsPublicImages(ctx context.Context, _ documentServer, owner documentOwner) error {
	return checkEach(map[string]sentFile{
		"a JPEG image": newJPEG(), "a PNG image": newPNG(), "a GIF image": newGIF(), "a WebP image": newWebP(),
	}, func(file sentFile) error {
		answer, err := owner.readPublished(ctx, file.named(punctuatedName))
		if strings.HasPrefix(strings.ToLower(answer.Headers.Get("Content-Disposition")), "attachment") {
			err = errors.Join(err, answer.Wrong("the image is a download"))
		}

		return err
	})
}

func downloadsPublicFile(file sentFile) func(context.Context, documentServer, documentOwner) error {
	return func(ctx context.Context, _ documentServer, owner documentOwner) error {
		answer, err := owner.readPublished(ctx, file.named(punctuatedName))

		return errors.Join(err, isAttachment(answer))
	}
}

func refusesAGuardedPublicFile(ctx context.Context, witness Witness) error {
	refusal := startRefusal{keysInDatabase(), []string{pictures}}

	return onSQLiteProject(refusesWithItsTables(refusal))(ctx, faultyWitness(witness, "guarded-public-file"))
}
