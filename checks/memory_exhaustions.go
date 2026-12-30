package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

const (
	// exhaustions are more than the 16 connections of a server to its database: one lost each time is then seen.
	exhaustions = 20
	// readersTogether are enough to reach several workers.
	readersTogether = 50
)

func memoryExhaustions() []Check {
	return onEachDatabase(Check{
		Says:  "stores nothing of an action that takes all the memory, and serves again, after a new start if it stopped",
		Rules: []string{"M8"}, Step: 9,
	}, servesAfterMemoryExhaustions)
}

// servesAfterMemoryExhaustions starts the server again when it stopped, as its host does.
func servesAfterMemoryExhaustions(ctx context.Context, own project) error {
	address, hasStopped := "", false
	limit := program.Settings{"MEMORY_LIMIT": "256MB"}

	err := own.withServer(ctx, limit, func(ctx context.Context, server projectServer) error {
		var err error
		if address, _, err = register(ctx, server.client); err != nil {
			return err
		}

		if err = exhaustMemory(ctx, server.client, address); err != nil {
			return err
		}

		if err = servesAsBefore(ctx, server.client, address); err != nil {
			_, exitErr := server.process.WaitForExit(ctx, noticeTime+endTime)
			hasStopped = exitErr == nil
		}

		return err
	})
	if !hasStopped {
		return err
	}

	return own.withServer(ctx, limit, func(ctx context.Context, server projectServer) error {
		return servesAsBefore(ctx, server.client, address)
	})
}

// exhaustMemory accepts a request without an answer: the server may stop before it writes one.
func exhaustMemory(ctx context.Context, client api.Client, address string) error {
	var failures []error

	for range exhaustions {
		if answer := client.Post(ctx, address+"/memory-exhaustions", ""); answer.Failure() == nil {
			failures = append(failures, answer.RefusesWith(http.StatusInternalServerError, "internal"))
		}
	}

	return errors.Join(failures...)
}

// servesAsBefore closes the parcel at the end, which only works when no exhausted action was stored.
func servesAsBefore(ctx context.Context, client api.Client, address string) error {
	err := isParcelOpen(ctx, client, address)
	answers := atOnce(readersTogether, func() api.Answer { return client.Get(ctx, address) })

	read, readErr := countOf(answers, http.StatusOK)
	if read != readersTogether {
		readErr = errors.Join(readErr, fmt.Errorf("%d reads of %d were answered", read, readersTogether))
	}

	return errors.Join(err, readErr, client.Post(ctx, address+"/closings", "").Is(http.StatusOK))
}
