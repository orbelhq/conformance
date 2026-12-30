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
)

func uploads() []Check {
	return []Check{
		{Says: "stores a file, and gives its name, its type and its size to the action",
			Rules: []string{"B5", "B7"}, Step: 10, Run: onDocumentOwner(givesTheFileToTheAction)},
		{Says: "receives the whole file before it opens the transaction",
			Rules: []string{"B5"}, Step: 10, Run: onDocumentOwner(receivesBeforeTheTransaction)},
		{Says: "stores a file under a name of its own, whatever the name that the caller gives",
			Rules: []string{"B8"}, Step: 10, Run: onDocumentOwner(choosesTheStoredName)},
		{Says: "writes the name of a file in no log",
			Rules: []string{"B8"}, Step: 10, Run: onDocumentOwner(hidesTheFileName)},
	}
}

func givesTheFileToTheAction(ctx context.Context, server documentServer, owner documentOwner) error {
	return checkEach(map[string]sentFile{
		"a PDF":       newPDF().named(punctuatedName),
		"a PNG image": newPNG(),
	}, func(file sentFile) error {
		var created documentView

		answer := owner.upload(ctx, documents, file, outcomeDone)

		err := answer.Read(http.StatusCreated, &created)
		if err != nil {
			return err
		}

		expected := documentView{created.ID, file.name, file.mediaType, len(file.content)}
		if created != expected {
			return answer.Wrong("the action received %v, expected %v", created, expected)
		}

		return server.stores(ctx, file)
	})
}

// receivesBeforeTheTransaction writes while a file arrives: SQLite lets one transaction write at a time.
func receivesBeforeTheTransaction(ctx context.Context, server documentServer, owner documentOwner) error {
	held, err := owner.holdUpload(ctx, newPDF())
	if err != nil {
		return err
	}

	time.Sleep(receptionTime)

	return errors.Join(server.receivesFromAnother(ctx), held.finish().Is(http.StatusCreated))
}

// receivesFromAnother checks that somebody else can create a document.
func (s documentServer) receivesFromAnother(ctx context.Context) error {
	other, err := s.signIn(ctx, "bob")
	if err == nil {
		_, err = other.createDocument(ctx, newPDF())
	}

	return err
}

func choosesTheStoredName(ctx context.Context, server documentServer, owner documentOwner) error {
	name := randomText()

	return checkEach(map[string]string{
		"a usual name":         name + ".pdf",
		"a path above":         "../../../" + name + ".pdf",
		"a path of Windows":    `..\..\` + name + ".pdf",
		"a path from the root": filepath.Join(server.program.Directory, name+".pdf"),
	}, func(given string) error {
		file := newPDF().named(given)

		_, err := owner.createDocument(ctx, file)

		return errors.Join(err, server.stores(ctx, file), hasNoPathWith(server.program.Directory, name))
	})
}

func hasNoPathWith(folder, name string) error {
	return fs.WalkDir(os.DirFS(folder), ".", func(path string, _ fs.DirEntry, err error) error {
		if err == nil && strings.Contains(path, name) {
			err = fmt.Errorf("a file of the disk has the name that the caller gave: %s", path)
		}

		return ignoreMissing(err)
	})
}

func hidesTheFileName(ctx context.Context, server documentServer, owner documentOwner) error {
	name := randomText()
	file := newPDF().named(name + ".pdf")
	send := func(file sentFile, outcome string) api.Answer { return owner.upload(ctx, documents, file, outcome) }

	return errors.Join(checkEach(map[string]struct {
		answer api.Answer
		status int
	}{
		"accepted":        {send(file, outcomeDone), http.StatusCreated},
		"of a false type": {send(file.announcedAs(pngType), outcomeDone), http.StatusUnsupportedMediaType},
		"too large":       {send(file.paddedTo(megabyte+1), outcomeDone), http.StatusRequestEntityTooLarge},
		"refused":         {send(file, outcomeRefused), http.StatusConflict},
		"of a failure":    {send(file, outcomeFailed), http.StatusInternalServerError},
	}, func(one struct {
		answer api.Answer
		status int
	}) error {
		_, err := server.process.Output.WaitForRequestLines(ctx, one.answer.RequestID)

		return errors.Join(one.answer.Is(one.status), err)
	}), server.writesNothingOf(name))
}

func (s documentServer) writesNothingOf(name string) error {
	for _, line := range s.process.Output.Logs() {
		if strings.Contains(line, name) {
			return fmt.Errorf("the name of a file is in the logs: %.800s", line)
		}
	}

	return nil
}
