package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

func listeners() []Check {
	return slices.Concat(
		onEachDatabaseWithNotes(Check{
			Says:  "does what listens to an event after the answer, once for each domain, and nothing for a refused action",
			Rules: []string{"F2", "F4", "F34", "F35", "V4", "V8"}, Step: 8,
		}, listensAfterTheAnswer),
		onEachDatabaseWithNotes(Check{
			Says:  "keeps the order of the events of each thing, and does each of them once, with two workers",
			Rules: []string{"F6", "F8", "V4"}, Step: 8,
		}, keepsTheOrderWithTwoWorkers),
		[]Check{{Says: "leaves the background work to the worker, unless `serve --with-worker` asks for both",
			Rules: []string{"F21"}, Step: 8, Run: onWitnessInJobs(onSQLiteProject(worksOnlyWhenAsked))}},
	)
}

// listensAfterTheAnswer proves two more things: a listener receives the identifier in a type of its own domain, and it
// ignores the field of the event that it does not read, the position of the note.
func listensAfterTheAnswer(ctx context.Context, server noteServer) error {
	order, err := server.placeOrder(ctx, "first")
	if err != nil {
		return err
	}

	refused := server.client.Post(ctx, orders+"/"+order+"/notes", `{"text":"refused","isRefused":true}`)

	err = errors.Join(
		refused.RefusesWith(http.StatusConflict, "note_refused"),
		server.hasPrinted(ctx, order, ""), server.hasCounted(ctx, order, 0),
	)
	if err != nil {
		return err
	}

	return server.whileWorkerRuns(ctx, func() error {
		err := errors.Join(server.waitUntilPrinted(ctx, order, "first"), server.waitUntilCounted(ctx, order, 1))

		time.Sleep(quietTime)

		return errors.Join(
			err, server.hasPrinted(ctx, order, "first"), server.hasCounted(ctx, order, 1),
			server.isPrintedBySystem(ctx, order),
		)
	})
}

func (s noteServer) isPrintedBySystem(ctx context.Context, order string) error {
	page, err := s.readPage(ctx, order)
	if err == nil && page.CallerID != "system" {
		err = fmt.Errorf("the identifier of the caller in the background is %q, expected `system`", page.CallerID)
	}

	return err
}

// keepsTheOrderWithTwoWorkers writes every note first: the workers have many jobs of one thing at the same time.
func keepsTheOrderWithTwoWorkers(ctx context.Context, server noteServer) error {
	const orderCount, noteCount = 5, 12

	var placed, texts []string

	for number := range noteCount {
		texts = append(texts, strconv.Itoa(number))
	}

	for range orderCount {
		order, err := server.placeOrder(ctx, texts...)
		if err != nil {
			return err
		}

		placed = append(placed, order)
	}

	return server.whileWorkerRuns(ctx, func() error {
		return server.whileWorkerRuns(ctx, func() error {
			err := server.waitUntilAllPrintedAndCounted(ctx, placed, texts)

			time.Sleep(quietTime)

			return errors.Join(err, server.waitUntilAllPrintedAndCounted(ctx, placed, texts))
		})
	})
}

func (s noteServer) waitUntilAllPrintedAndCounted(ctx context.Context, placed, texts []string) error {
	var err error

	for _, order := range placed {
		err = errors.Join(
			err,
			s.waitUntilPrinted(ctx, order, strings.Join(texts, ",")),
			s.waitUntilCounted(ctx, order, len(texts)),
		)
	}

	return err
}

// worksOnlyWhenAsked starts the same project twice: first the API alone, then with the background work.
func worksOnlyWhenAsked(ctx context.Context, own project) error {
	order := ""

	err := onNoteProject(func(ctx context.Context, server noteServer) error {
		var err error

		order, err = server.placeOrder(ctx, "first")

		time.Sleep(quietTime)

		return errors.Join(err, server.hasPrinted(ctx, order, ""))
	})(ctx, own)
	if err != nil {
		return err
	}

	withWorker := onServerStartedWith(
		program.Program.ServeWithWorker, own.settings, func(ctx context.Context, both *program.Server) error {
			return noteServer{own, api.Client{Address: both.Address}}.waitUntilPrinted(ctx, order, "first")
		},
	)

	return withWorker(ctx, Witness{Program: own.program})
}
