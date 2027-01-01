package checks

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/orbelhq/conformance/program"
)

const (
	// timeForNewTries is enough for a failure to be tried again by itself: the first delay is about one second.
	timeForNewTries = 20 * time.Second
	// maximumDeaths is the number of workers that one job may stop.
	maximumDeaths = 3
)

func failedJobs() []Check {
	return []Check{
		{Says: "holds only the next events of the same thing, in the same domain, while a listener fails, then goes on",
			Rules: []string{"F4", "F8", "F9", "F24"}, Step: 8, Run: onNoteWitness(holdsOnlyTheSameThing)},
		{Says: "sets aside at once a job that the business refuses, until a person asks to try it again",
			Rules: []string{"F10", "F11", "F24"}, Step: 8, Run: onNoteWitness(setsARefusalAside)},
		{Says: "sets aside at the first try a job that looks for a thing that does not exist",
			Rules: []string{"F10", "O12"}, Step: 8, Run: onNoteWitness(setsAMissingThingAside)},
		{Says: "sets aside a job that stops the worker three times, and does the others",
			Rules: []string{"F5", "F10"}, Step: 8, Run: onNoteWitness(setsADeadlyJobAside)},
	}
}

// placeTwoOrders gives an order whose first note needs a ready printer, and another one that needs nothing.
func (s noteServer) placeTwoOrders(ctx context.Context, heldNotes ...string) (held, free string, err error) {
	held, heldErr := s.placeOrder(ctx, heldNotes...)
	free, freeErr := s.placeOrder(ctx, "free", "more")

	return held, free, errors.Join(heldErr, freeErr)
}

func holdsOnlyTheSameThing(ctx context.Context, server noteServer) error {
	held, free, err := server.placeTwoOrders(ctx, fragileNote, "next")
	if err = errors.Join(err, server.changePrinter(ctx, printerJammed)); err != nil {
		return err
	}

	return server.whileWorkerRuns(ctx, func() error {
		err := errors.Join(server.waitUntilPrinted(ctx, free, "free,more"), server.waitUntilCounted(ctx, held, 2))

		time.Sleep(quietTime)

		return errors.Join(
			err,
			server.hasPrinted(ctx, held, ""),
			server.changePrinter(ctx, printerReady),
			server.waitUntilPrinted(ctx, held, fragileNote+",next"),
			server.hasCounted(ctx, held, 2),
		)
	})
}

// setsARefusalAside adds the next note late: until then, the refused job is the only one that `jobs` can show.
func setsARefusalAside(ctx context.Context, server noteServer) error {
	held, free, err := server.placeTwoOrders(ctx, fragileNote)
	if err = errors.Join(err, server.changePrinter(ctx, printerLocked)); err != nil {
		return err
	}

	return server.whileWorkerRuns(ctx, func() error {
		err := errors.Join(
			server.waitUntilPrinted(ctx, free, "free,more"),
			server.waitUntilCounted(ctx, held, 1),
			server.waitUntilCounted(ctx, free, 2),
		)
		if err != nil {
			return err
		}

		time.Sleep(quietTime)

		err = errors.Join(
			server.showsJobsOf(ctx, "PrintNote"),
			server.changePrinter(ctx, printerReady),
			server.addNote(ctx, held, "next"),
			server.waitUntilCounted(ctx, held, 2),
		)

		time.Sleep(timeForNewTries)

		return errors.Join(
			err,
			server.hasPrinted(ctx, held, ""),
			server.succeeds(ctx, program.RetryJobs),
			server.waitUntilPrinted(ctx, held, fragileNote+",next"),
		)
	})
}

func setsAMissingThingAside(ctx context.Context, server noteServer) error {
	if _, err := server.placeOrder(ctx, missingNote); err != nil {
		return err
	}

	return server.whileRuns(ctx, program.Work, func(worker *program.Server) error {
		// The line `job.failed` is the one of a job that will be tried again.
		return errors.Join(
			waitForLine(ctx, worker, "job.set_aside", "error"),
			sleep(ctx, quietTime),
			checkLines(worker, eventLines{"job.set_aside", "error", 1}),
			checkLines(worker, eventLines{"job.failed", "warn", 0}),
			server.showsJobsOf(ctx, "PrintNote"),
		)
	})
}

func (p project) showsJobsOf(ctx context.Context, action string) error {
	result, err := p.program.Run(ctx, p.settings, program.ShowJobs)
	if err == nil && (result.Code != 0 || !strings.Contains(result.Text, action)) {
		err = fmt.Errorf("`jobs` does not show %s, code %d: %.800s", action, result.Code, result.Text)
	}

	return err
}

// setsADeadlyJobAside starts a new worker several times. The other order comes later: a job that a worker does at the
// same time as the deadly one dies with it.
func setsADeadlyJobAside(ctx context.Context, server noteServer) error {
	held, err := server.placeOrder(ctx, deadlyNote, "next")
	deaths, countErr := server.countDeaths(ctx, maximumDeaths+2)

	if err = errors.Join(err, countErr); err != nil {
		return err
	}

	if deaths != maximumDeaths {
		return fmt.Errorf("the job stopped a worker %d times, expected %d", deaths, maximumDeaths)
	}

	free, err := server.placeOrder(ctx, "free")
	if err != nil {
		return err
	}

	err = server.whileWorkerRuns(ctx, func() error {
		return errors.Join(server.waitUntilPrinted(ctx, free, "free"), server.hasPrinted(ctx, held, ""))
	})

	return errors.Join(err, server.triesTheDeadlyJobAgain(ctx))
}

// triesTheDeadlyJobAgain proves that the job was set aside, and not lost: a person can ask for it again.
func (s noteServer) triesTheDeadlyJobAgain(ctx context.Context) error {
	err := s.succeeds(ctx, program.RetryJobs)

	deaths, countErr := s.countDeaths(ctx, 1)
	if err = errors.Join(err, countErr); err == nil && deaths == 0 {
		err = errors.New("`jobs retry --all` did not try again the job that stopped the worker")
	}

	return err
}

// countDeaths starts workers one after the other, and counts how many times the deadly job stopped one.
func (s noteServer) countDeaths(ctx context.Context, workerCount int) (int, error) {
	var err error

	deaths := 0

	for range workerCount {
		err = errors.Join(err, s.whileRuns(ctx, program.Work, func(worker *program.Server) error {
			time.Sleep(longerThanAReservation)

			deaths += countEvents(worker, printerBroken)

			return nil
		}))
	}

	return deaths, err
}
