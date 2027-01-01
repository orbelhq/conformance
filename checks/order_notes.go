package checks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

const (
	// Two actions listen to each note that an order receives, in two domains: one prints it, the other counts it.
	printedPages = "/v1/printed-pages/"
	countedNotes = "/v1/note-counts/"

	// These are states of the printer. It fails while it is jammed, and refuses while it is locked.
	printerReady  = "ready"
	printerJammed = "jammed"
	printerLocked = "locked"

	// Printing these texts does something else first. Only `fragile` and `endless` look at the state of the printer.
	fragileNote = "fragile"
	slowNote    = "slow"
	endlessNote = "endless"
	deadlyNote  = "deadly"
	missingNote = "missing"

	// Printing the text `slow` lasts this long.
	printingTime = 4 * time.Second

	// The witness writes these events in the logs, before a long work and before the death of its process.
	printerBusy   = "printer.busy"
	printerBroken = "printer.broken"
)

// noteServer is a server of the witness that does background work. Its worker starts when a check asks.
type noteServer struct {
	project

	client api.Client
}

type printedPage struct {
	Texts    string `json:"texts"`
	CallerID string `json:"callerId"`
}

func onNoteWitness(run func(context.Context, noteServer) error) func(context.Context, Witness) error {
	return onNoteWitnessIn("jobs", run)
}

func onNoteWitnessIn(
	folder string, run func(context.Context, noteServer) error,
) func(context.Context, Witness) error {
	return onWitnessIn(folder, onSQLiteProject(onNoteProject(run)))
}

func onEachDatabaseWithNotes(check Check, run func(context.Context, noteServer) error) []Check {
	return eachOn(onWitnessInJobs, onEachDatabase(check, onNoteProject(run)))
}

func onWitnessInJobs(run func(context.Context, Witness) error) func(context.Context, Witness) error {
	return onWitnessIn("jobs", run)
}

func onNoteProject(run func(context.Context, noteServer) error) func(context.Context, project) error {
	return func(ctx context.Context, own project) error {
		return onProjectServer(func(ctx context.Context, client api.Client) error {
			return run(ctx, noteServer{own, client})
		})(ctx, own)
	}
}

// placeOrder gives the identifier of a new order that receives these notes.
func (s noteServer) placeOrder(ctx context.Context, notes ...string) (string, error) {
	var placed struct {
		ID string `json:"id"`
	}

	err := s.client.Post(ctx, orders, "{}").Read(http.StatusCreated, &placed)
	for _, note := range notes {
		err = errors.Join(err, s.addNote(ctx, placed.ID, note))
	}

	return placed.ID, err
}

func (s noteServer) addNote(ctx context.Context, order, text string) error {
	return s.sendNote(ctx, order, text).Is(http.StatusNoContent)
}

func (s noteServer) sendNote(ctx context.Context, order, text string) api.Answer {
	return s.client.Post(ctx, orders+"/"+order+"/notes", "{"+field("text", text)+"}")
}

// hasNoteCount checks the number of notes that the order itself keeps.
func (s noteServer) hasNoteCount(ctx context.Context, order string, expected int) error {
	var shown struct {
		NoteCount int `json:"noteCount"`
	}

	answer := s.client.Get(ctx, orders+"/"+order)

	err := answer.Read(http.StatusOK, &shown)
	if err == nil && shown.NoteCount != expected {
		err = answer.Wrong("the order has %d notes, expected %d", shown.NoteCount, expected)
	}

	return err
}

func (s noteServer) addRefusedNote(ctx context.Context, order string) error {
	return s.client.Post(ctx, orders+"/"+order+"/notes", `{"text":"refused","isRefused":true}`).
		RefusesWith(http.StatusConflict, "note_refused")
}

func (s noteServer) changePrinter(ctx context.Context, state string) error {
	return s.client.Post(ctx, "/v1/printer-states", "{"+field("state", state)+"}").Is(http.StatusNoContent)
}

func (s noteServer) readPage(ctx context.Context, order string) (printedPage, error) {
	var page printedPage

	err := s.client.Get(ctx, printedPages+order).Read(http.StatusOK, &page)

	return page, err
}

// hasPrinted checks the texts that are printed for an order, in their order. A comma is between two of them.
func (s noteServer) hasPrinted(ctx context.Context, order, texts string) error {
	page, err := s.readPage(ctx, order)
	if err == nil && page.Texts != texts {
		err = fmt.Errorf("the page of the order %s has %q, expected %q", order, page.Texts, texts)
	}

	return err
}

func (s noteServer) hasCounted(ctx context.Context, order string, total int) error {
	var count struct {
		Total int `json:"total"`
	}

	answer := s.client.Get(ctx, countedNotes+order)

	err := answer.Read(http.StatusOK, &count)
	if err == nil && count.Total != total {
		err = answer.Wrong("%d notes should be counted", total)
	}

	return err
}

func (s noteServer) waitUntilPrinted(ctx context.Context, order, texts string) error {
	return askUntilRight(ctx, func() error { return s.hasPrinted(ctx, order, texts) })
}

func (s noteServer) waitUntilCounted(ctx context.Context, order string, total int) error {
	return askUntilRight(ctx, func() error { return s.hasCounted(ctx, order, total) })
}

// whilePrinterWorks starts a worker, and lets the check go on once a long printing has started in it.
func (s noteServer) whilePrinterWorks(ctx context.Context, run func(*program.Server) error) error {
	return s.whileRuns(ctx, program.Work, func(worker *program.Server) error {
		err := askUntilRight(ctx, func() error {
			if countEvents(worker, printerBusy) == 0 {
				return errors.New("the worker did not start to print")
			}

			return nil
		})
		if err != nil {
			return err
		}

		return run(worker)
	})
}

func countEvents(server *program.Server, name string) int {
	count := 0

	for _, text := range server.Output.Logs() {
		var line program.Line
		if json.Unmarshal([]byte(text), &line) == nil && line["event.name"] == name {
			count++
		}
	}

	return count
}
