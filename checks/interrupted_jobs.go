package checks

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/orbelhq/conformance/program"
)

const (
	// longerThanAReservation is more than one and a half times the six seconds that a job of the witness may last.
	longerThanAReservation = 11 * time.Second
	// timeToInterrupt is far less than the 60 seconds of a job that declares no limit.
	timeToInterrupt = 20 * time.Second
	// workerStopLimit is more than the 25 seconds that a worker may take to stop.
	workerStopLimit = 30 * time.Second
)

func interruptedJobs() []Check {
	return slices.Concat(
		[]Check{
			{Says: "finishes the job in progress before the worker stops",
				Rules: []string{"F19"}, Step: 8, Run: onNoteWitness(finishesBeforeTheStop)},
			{Says: "interrupts a job that lasts longer than its limit, and tries it again",
				Rules: []string{"F9", "F12"}, Step: 8, Run: onNoteWitness(interruptsAnEndlessJob)},
		},
		onEachDatabaseWithNotes(Check{
			Says:  "does with another worker the job of a worker that was killed, once",
			Rules: []string{"F5", "F6", "P7", "V4"}, Step: 8,
		}, takesOverFromAKilledWorker),
		onEachDatabaseWithNotes(Check{
			Says:  "does a job once when its worker is frozen longer than its reservation, then wakes up",
			Rules: []string{"F6", "P7", "V4"}, Step: 8,
		}, doesOnceAfterAFrozenWorker),
	)
}

func finishesBeforeTheStop(ctx context.Context, server noteServer) error {
	order, err := server.placeOrder(ctx, slowNote)
	if err != nil {
		return err
	}

	return server.whilePrinterWorks(ctx, func(worker *program.Server) error {
		if err := errors.Join(server.hasPrinted(ctx, order, ""), worker.AskToStop()); err != nil {
			return err
		}

		_, err := worker.WaitForExit(ctx, workerStopLimit)

		return errors.Join(err, server.hasPrinted(ctx, order, slowNote))
	})
}

// interruptsAnEndlessJob asks again and again to change the printer. The try holds SQLite: the change is accepted only
// once the try is interrupted.
func interruptsAnEndlessJob(ctx context.Context, server noteServer) error {
	order, err := server.placeOrder(ctx, endlessNote)
	if err = errors.Join(err, server.changePrinter(ctx, printerJammed)); err != nil {
		return err
	}

	return server.whilePrinterWorks(ctx, func(*program.Server) error {
		err := askWithin(ctx, timeToInterrupt, func() error { return server.changePrinter(ctx, printerReady) })

		return errors.Join(err, server.waitUntilPrinted(ctx, order, endlessNote))
	})
}

func takesOverFromAKilledWorker(ctx context.Context, server noteServer) error {
	order, err := server.placeOrder(ctx, slowNote)
	if err != nil {
		return err
	}

	err = server.whilePrinterWorks(ctx, func(*program.Server) error { return nil })
	if err = errors.Join(err, server.hasPrinted(ctx, order, "")); err != nil {
		return err
	}

	return server.whileWorkerRuns(ctx, func() error {
		err := errors.Join(server.waitUntilPrinted(ctx, order, slowNote), server.waitUntilCounted(ctx, order, 1))

		time.Sleep(longerThanAReservation)

		return errors.Join(err, server.hasPrinted(ctx, order, slowNote), server.hasCounted(ctx, order, 1))
	})
}

func doesOnceAfterAFrozenWorker(ctx context.Context, server noteServer) error {
	order, err := server.placeOrder(ctx, slowNote)
	if err != nil {
		return err
	}

	return server.whilePrinterWorks(ctx, func(frozen *program.Server) error {
		if err := errors.Join(server.hasPrinted(ctx, order, ""), frozen.Freeze()); err != nil {
			return err
		}

		return server.whileWorkerRuns(ctx, func() error {
			time.Sleep(longerThanAReservation)

			err := errors.Join(frozen.WakeUp(), server.waitUntilPrinted(ctx, order, slowNote))

			time.Sleep(longerThanAReservation)

			return errors.Join(err, server.hasPrinted(ctx, order, slowNote), server.waitUntilCounted(ctx, order, 1))
		})
	})
}
