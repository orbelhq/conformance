package checks

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/orbelhq/conformance/api"
)

// defaultFileLimit is the limit of a file whose field says none.
const defaultFileLimit = 10 * megabyte

func refusedUploads() []Check {
	return []Check{
		{Says: "refuses a file whose type the field does not accept",
			Rules: []string{"B7"}, Step: 10, Run: onDocumentOwner(refusesAnUnacceptedType)},
		{Says: "refuses a file whose first bytes are not those of its type",
			Rules: []string{"B7"}, Step: 10, Run: onDocumentOwner(refusesAFalseType)},
		{Says: "refuses a file above the size of its field",
			Rules: []string{"B7"}, Step: 10, Run: onDocumentOwner(limitsAFile(documents, newPDF(), megabyte))},
		{Says: "refuses a file above 10 megabytes when its field says no size",
			Rules: []string{"B7"}, Step: 10, Run: onDocumentOwner(limitsAFile(archives, newZip(), defaultFileLimit))},
		{Says: "refuses a form on a route that receives no file",
			Rules: []string{"B7"}, Step: 10, Run: onDocumentOwner(refusesAFormForNoFile)},
		{Says: "refuses JSON on a route that receives a file, even an optional one",
			Rules: []string{"B7"}, Step: 10, Run: onDocumentOwner(refusesJSONForAFile)},
		{Says: "refuses a form that is cut or not well written, and keeps nothing of it",
			Rules: []string{"H25"}, Step: 10, Run: onDocumentOwner(refusesUnreadableForms)},
		{Says: "refuses a cut form even when its file can be left out",
			Rules: []string{"H25"}, Step: 10, Run: onDocumentOwner(refusesACutFormForAnOptionalFile)},
		{Says: "names the field whose file is missing",
			Rules: []string{"B7"}, Step: 10, Run: onDocumentOwner(namesAMissingFile)},
	}
}

func refusesAnUnacceptedType(ctx context.Context, server documentServer, owner documentOwner) error {
	return checkEach(map[string]sentFile{
		"a GIF image": newGIF(),
		"no type":     newPDF().announcedAs(""),
	}, server.refusesTypeOf(ctx, owner))
}

func refusesAFalseType(ctx context.Context, server documentServer, owner documentOwner) error {
	return checkEach(map[string]sentFile{
		"a PDF that says PNG":          newPDF().announcedAs(pngType),
		"a PNG image that says PDF":    newPNG().announcedAs(pdfType),
		"a page of HTML that says PDF": newFile(pdfType, "<!DOCTYPE html><script>alert(1)</script>"),
	}, server.refusesTypeOf(ctx, owner))
}

func (s documentServer) refusesTypeOf(ctx context.Context, owner documentOwner) func(sentFile) error {
	return func(file sentFile) error {
		return errors.Join(
			owner.upload(ctx, documents, file, outcomeDone).
				RefusesWith(http.StatusUnsupportedMediaType, "unsupported_media_type"),
			s.erases(ctx, file),
		)
	}
}

// limitsAFile checks both sides of the limit of a field.
func limitsAFile(
	address string, file sentFile, limit int,
) func(context.Context, documentServer, documentOwner) error {
	return func(ctx context.Context, server documentServer, owner documentOwner) error {
		largest := file.paddedTo(limit)
		tooLarge := newFile(file.mediaType, file.content).paddedTo(limit + 1)

		return errors.Join(
			owner.upload(ctx, address, largest, outcomeDone).Is(http.StatusCreated),
			server.stores(ctx, largest),
			owner.upload(ctx, address, tooLarge, outcomeDone).
				RefusesWith(http.StatusRequestEntityTooLarge, "too_large"),
			server.erases(ctx, tooLarge),
		)
	}
}

func refusesAFormForNoFile(ctx context.Context, _ documentServer, owner documentOwner) error {
	return owner.upload(ctx, reports, newPDF(), outcomeDone).
		RefusesWith(http.StatusUnsupportedMediaType, "unsupported_media_type")
}

func namesAMissingFile(ctx context.Context, _ documentServer, owner documentOwner) error {
	return owner.sendFormWithoutFile(ctx, documents).Blames("file: required")
}

func (o documentOwner) sendFormWithoutFile(ctx context.Context, address string) api.Answer {
	const form = "--end-of-part\r\nContent-Disposition: form-data; name=\"outcome\"\r\n\r\ndone\r\n--end-of-part--\r\n"

	headers := o.authorization()
	headers["Content-Type"] = "multipart/form-data; boundary=end-of-part"

	return o.client.Send(ctx, api.Request{Method: http.MethodPost, Path: address, Body: form, Headers: headers})
}

func refusesUnreadableForms(ctx context.Context, server documentServer, owner documentOwner) error {
	file := newPDF()

	request, err := owner.uploadRequest(documents, file, outcomeDone)
	if err != nil {
		return err
	}

	untilTheFile, _, _ := strings.Cut(request.Body, file.mark)
	refusals := checkEach(map[string]string{
		"cut in its file":          untilTheFile + file.mark,
		"cut before its end":       request.Body[:strings.LastIndex(request.Body, "\r\n--")],
		"parts without a name":     strings.ReplaceAll(request.Body, "form-data; name=", "form-data; title="),
		"a header without a colon": strings.ReplaceAll(request.Body, "Content-Disposition:", "Content-Disposition"),
	}, func(body string) error {
		request.Body = body

		return owner.client.Send(ctx, request).RefusesWith(http.StatusBadRequest, "invalid_form")
	})

	return errors.Join(refusals, server.erases(ctx, file))
}

// refusesACutFormForAnOptionalFile checks that a cut form is not taken for one that leaves the file out.
func refusesACutFormForAnOptionalFile(ctx context.Context, _ documentServer, owner documentOwner) error {
	kept := newPDF()

	document, err := owner.createDocument(ctx, kept)
	request, requestErr := owner.uploadRequest(document+"/replace-file", newPDF(), outcomeDone)
	request.Body = request.Body[:len(request.Body)/2]

	return errors.Join(
		err, requestErr,
		owner.client.Send(ctx, request).RefusesWith(http.StatusBadRequest, "invalid_form"),
		owner.receives(ctx, document, kept),
	)
}

func refusesJSONForAFile(ctx context.Context, _ documentServer, owner documentOwner) error {
	file := newPDF()

	document, err := owner.createDocument(ctx, file)
	if err != nil {
		return err
	}

	return errors.Join(
		owner.postOutcome(ctx, documents, outcomeDone).
			RefusesWith(http.StatusUnsupportedMediaType, "unsupported_media_type"),
		owner.postOutcome(ctx, document+"/replace-file", outcomeDone).
			RefusesWith(http.StatusUnsupportedMediaType, "unsupported_media_type"),
		owner.sendFormWithoutFile(ctx, document+"/replace-file").Is(http.StatusNoContent),
		owner.receives(ctx, document, file),
	)
}
