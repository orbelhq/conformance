package checks

import (
	"context"
	"errors"
	"fmt"

	"github.com/orbelhq/conformance/program"
)

func jobLogs() []Check {
	return []Check{
		{Says: "writes in the logs a job that is done, one that fails, and one that is set aside",
			Rules: []string{"O12"}, Step: 8, Run: onNoteWitness(writesWhatJobsBecome)},
		{Says: "writes in the logs the start and the stop of the worker",
			Rules: []string{"O12"}, Step: 8, Run: onNoteWitness(writesTheStartAndTheStopOfTheWorker)},
	}
}

// writesWhatJobsBecome jams the printer, then locks it: the job that prints fails, then is
// refused. The two other jobs of the note are done.
func writesWhatJobsBecome(ctx context.Context, server noteServer) error {
	order, err := server.placeOrder(ctx, fragileNote)
	if err = errors.Join(err, server.changePrinter(ctx, printerJammed)); err != nil {
		return err
	}

	return server.whileRuns(ctx, program.Work, func(worker *program.Server) error {
		err := errors.Join(
			server.waitUntilCounted(ctx, order, 1),
			waitForLine(ctx, worker, "job.failed", "warn"),
			checkLines(worker, eventLines{"job.set_aside", "error", 0}),
		)
		if err != nil {
			return err
		}

		return errors.Join(
			server.changePrinter(ctx, printerLocked), waitForLine(ctx, worker, "job.set_aside", "error"),
			waitForLines(ctx, worker, eventLines{"job.done", "info", 2}),
			checkLines(worker, eventLines{"job.set_aside", "error", 1}),
		)
	})
}

func writesTheStartAndTheStopOfTheWorker(ctx context.Context, server noteServer) error {
	return server.whileRuns(ctx, program.Work, func(worker *program.Server) error {
		if err := waitForLine(ctx, worker, "sys_startup", "info"); err != nil {
			return err
		}

		if err := worker.AskToStop(); err != nil {
			return err
		}

		_, err := worker.WaitForExit(ctx, workerStopLimit)

		return errors.Join(err, wrote(worker, "sys_shutdown", "info"))
	})
}

func waitForLine(ctx context.Context, server *program.Server, event, level string) error {
	return askUntilRight(ctx, func() error { return wrote(server, event, level) })
}

// eventLines are the lines of the logs with one event, at one level.
type eventLines struct {
	event string
	level string
	count int
}

func waitForLines(ctx context.Context, server *program.Server, expected eventLines) error {
	return askUntilRight(ctx, func() error { return checkLines(server, expected) })
}

func checkLines(server *program.Server, expected eventLines) error {
	count, err := countLines(server, expected.event, expected.level)
	if err == nil && count != expected.count {
		err = fmt.Errorf("%d lines %s at the level %s, expected %d", count, expected.event, expected.level, expected.count)
	}

	return err
}

func countLines(server *program.Server, event, level string) (int, error) {
	lines, err := server.Output.Lines()
	count := 0

	for _, line := range lines {
		if line.Is(event, level) {
			count++
		}
	}

	return count, err
}
