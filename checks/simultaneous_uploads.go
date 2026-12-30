package checks

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/orbelhq/conformance/api"
)

const (
	uploadsPerAccount = 2
	uploadsPerServer  = 8
)

// receptionTime lets the server read what arrived, or see that nothing more comes: nothing outside shows it.
const receptionTime = time.Second

func simultaneousUploads() []Check {
	return []Check{
		{Says: "receives two files at a time from one account, and refuses the third before it reads it",
			Rules: []string{"B44"}, Step: 10, Run: onDocumentOwner(limitsTheUploadsOfAnAccount)},
		{Says: "receives eight files at a time, and refuses the ninth before it reads it",
			Rules: []string{"B44"}, Step: 10, Run: onDocumentServer(limitsTheUploadsOfTheServer)},
		{Says: "keeps nothing of the uploads that are cut, and gives their places to others",
			Rules: []string{"B44", "B6"}, Step: 10, Run: onDocumentOwner(forgetsCutUploads)},
	}
}

// heldUpload is a file whose second half has not left yet.
type heldUpload struct {
	body   *io.PipeWriter
	rest   string
	answer <-chan api.Answer
}

// holdUpload sends the first half of a request that creates a document. The file is large enough for this half to
// leave: a client keeps the first kilobytes until it has more.
func (o documentOwner) holdUpload(ctx context.Context, file sentFile) (heldUpload, error) {
	request, err := o.uploadRequest(documents, file.paddedTo(megabyte/2), outcomeDone)
	if err != nil {
		return heldUpload{}, err
	}

	reader, writer := io.Pipe()
	answer := make(chan api.Answer, 1)
	half := len(request.Body) / 2

	go func() {
		answer <- o.client.SendWithBody(ctx, request, reader)
	}()

	_, err = io.WriteString(writer, request.Body[:half])

	return heldUpload{writer, request.Body[half:], answer}, err
}

// finish sends the second half. When it cannot leave, the answer says why.
func (u heldUpload) finish() api.Answer {
	_, writeErr := io.WriteString(u.body, u.rest)
	closeErr := u.body.Close()

	answer := <-u.answer
	if answer.Failure() != nil {
		return api.Failed(errors.Join(answer.Failure(), writeErr, closeErr))
	}

	return answer
}

// cut ends the connection before the second half.
func (u heldUpload) cut() error {
	return u.body.CloseWithError(io.ErrUnexpectedEOF)
}

func hasRetryAfter(answer api.Answer) error {
	seconds, err := strconv.Atoi(answer.Headers.Get("Retry-After"))
	if err != nil || seconds < 1 {
		return answer.Wrong("Retry-After is %q, expected a number of seconds", answer.Headers.Get("Retry-After"))
	}

	return nil
}

func limitsTheUploadsOfAnAccount(ctx context.Context, server documentServer, owner documentOwner) error {
	return owner.whileUploading(ctx, uploadsPerAccount, func() error {
		return errors.Join(
			server.receivesFromAnother(ctx),
			owner.isRefusedBeforeTheFile(ctx, http.StatusTooManyRequests, "too_many_requests"),
		)
	})
}

func limitsTheUploadsOfTheServer(ctx context.Context, server documentServer) error {
	return server.whileAccountsUpload(ctx, uploadsPerServer/uploadsPerAccount, func() error {
		last, err := server.signIn(ctx, "last")
		if err != nil {
			return err
		}

		return last.isRefusedBeforeTheFile(ctx, http.StatusServiceUnavailable, "busy")
	})
}

// whileAccountsUpload has this number of accounts send as many files as they can.
func (s documentServer) whileAccountsUpload(ctx context.Context, accounts int, run func() error) error {
	if accounts == 0 {
		return run()
	}

	owner, err := s.signIn(ctx, "user-"+strconv.Itoa(accounts))
	if err != nil {
		return err
	}

	return owner.whileUploading(ctx, uploadsPerAccount, func() error {
		return s.whileAccountsUpload(ctx, accounts-1, run)
	})
}

// whileUploading holds this number of uploads. Each one must succeed at its end, and leave its place to another.
func (o documentOwner) whileUploading(ctx context.Context, count int, run func() error) error {
	var all []heldUpload

	for range count {
		held, err := o.holdUpload(ctx, newPDF())
		if err != nil {
			return err
		}

		all = append(all, held)
	}

	time.Sleep(receptionTime)

	err := run()
	for _, held := range all {
		err = errors.Join(err, held.finish().Is(http.StatusCreated))
	}

	_, afterwards := o.createDocument(ctx, newPDF())

	return errors.Join(err, afterwards)
}

// isRefusedBeforeTheFile announces a file, and sends nothing of it. An HTTP server may first wait for a small body.
func (o documentOwner) isRefusedBeforeTheFile(ctx context.Context, status int, code string) error {
	request, err := o.uploadRequest(documents, newPDF().paddedTo(megabyte/2), outcomeDone)
	if err != nil {
		return err
	}

	answer := o.client.SendHeadersOnly(ctx, request, len(request.Body))

	return errors.Join(answer.RefusesWith(status, code), hasRetryAfter(answer))
}

func forgetsCutUploads(ctx context.Context, server documentServer, owner documentOwner) error {
	file := newPDF()

	for range uploadsPerAccount {
		held, err := owner.holdUpload(ctx, file)
		if err != nil {
			return err
		}

		time.Sleep(receptionTime)

		if err = held.cut(); err != nil {
			return err
		}
	}

	time.Sleep(receptionTime)

	_, err := owner.createDocument(ctx, newPDF())

	return errors.Join(err, server.erases(ctx, file))
}
