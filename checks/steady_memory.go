package checks

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/metrics"
	"github.com/orbelhq/conformance/program"
)

const (
	warmUp       = 5 * time.Minute
	steadyPeriod = 20 * time.Minute
	// mostMemoryRatio is what the rules accept between the end of the steady period and its start.
	mostMemoryRatio = 1.05
	// readingPeriod is how long the memory is read, at the start of the steady period and at its end.
	readingPeriod = time.Minute
	// senders ask at the same time, and each one asks 5 times in a second.
	senders      = 10
	senderPeriod = 200 * time.Millisecond
)

func steadyMemory() []Check {
	return []Check{
		{Says: "takes 5% more memory at most after 20 minutes of the same load",
			Rules: []string{"M10", "M4"}, Step: 9, MeasuresMemory: true, Limit: warmUp + steadyPeriod + 5*time.Minute,
			Run: onNewSQLiteServer(program.Settings{
				"TRUSTED_PROXIES": "127.0.0.1", "IDEMPOTENCY_STORE": "database",
			}, keepsItsMemory)},
	}
}

// keepsItsMemory stops at once when the load fails: the memory of a server that does nothing says nothing.
func keepsItsMemory(ctx context.Context, server *program.Server) error {
	loaded, stop := context.WithCancelCause(ctx)
	defer stop(nil)

	load := steadyLoad{client: api.Client{Address: server.Address}, start: time.Now()}

	var running sync.WaitGroup

	for sender := range senders {
		running.Go(func() {
			if err := load.send(loaded, sender); err != nil {
				stop(err)
			}
		})
	}

	err := staysWithinLimit(loaded, server)

	switch {
	case loaded.Err() != nil:
		err = context.Cause(loaded)
	case err == nil:
		err = load.wasSteady()
	}

	stop(nil)
	running.Wait()

	return err
}

func staysWithinLimit(ctx context.Context, server *program.Server) error {
	before, err := medianMemoryAfter(ctx, server, warmUp)
	if err != nil {
		return err
	}

	after, err := medianMemoryAfter(ctx, server, steadyPeriod-readingPeriod)
	if err == nil && after > before*mostMemoryRatio {
		err = fmt.Errorf("the memory goes from %.0f to %.0f bytes in %s of the same load", before, after, steadyPeriod)
	}

	return err
}

// medianMemoryAfter waits, then reads the memory during a minute: one reading can come just before the language frees
// what it no longer needs.
func medianMemoryAfter(ctx context.Context, server *program.Server, wait time.Duration) (float64, error) {
	const readings = 30

	if err := sleep(ctx, wait); err != nil {
		return 0, err
	}

	found := make([]float64, 0, readings)

	for range readings {
		page, err := metrics.Read(ctx, server.Metrics)
		if err != nil {
			return 0, err
		}

		memory, err := page.Value("process_resident_memory_bytes", nil)
		if err = errors.Join(err, sleep(ctx, readingPeriod/readings)); err != nil {
			return 0, err
		}

		found = append(found, memory)
	}

	slices.Sort(found)

	return found[readings/2], nil
}
