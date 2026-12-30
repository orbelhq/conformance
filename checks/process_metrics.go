package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"runtime"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/metrics"
	"github.com/orbelhq/conformance/program"
)

const (
	// mebibyte is less than what a program takes: a core that counts in kilobytes or in pages shows less.
	mebibyte = 1 << 20
	// mostMemory is more than what a server of the witness can take.
	mostMemory = 1 << 40
)

func processMetrics() []Check {
	return []Check{
		{Says: "says how much memory it takes, and gives no copy of it",
			Rules: []string{"M11", "O18"}, Step: 9, Run: onNewSQLiteServer(nil, measuresItsMemory)},
		{Says: "says how much processor time it takes",
			Rules: []string{"O18"}, Step: 9, Run: onNewSQLiteServer(nil, measuresItsProcessorTime)},
	}
}

func measuresItsMemory(ctx context.Context, server *program.Server) error {
	client := api.Client{Address: server.Address}

	// These addresses give a copy of the memory in the usual tools of Go and of Spring Boot.
	return errors.Join(
		client.Get(ctx, "/debug/pprof/heap").Refuses(http.StatusNotFound),
		client.Get(ctx, "/actuator/heapdump").Refuses(http.StatusNotFound),
		askUntilRight(ctx, func() error {
			page, err := metrics.Read(ctx, server.Metrics)
			if err != nil {
				return err
			}

			memory, err := page.Value("process_resident_memory_bytes", nil)
			if err == nil && (memory < mebibyte || memory > mostMemory) {
				err = fmt.Errorf("the program takes %g bytes of memory", memory)
			}

			return err
		}),
	)
}

// measuresItsProcessorTime makes the core work until its time grows, by no more than what the processors can give.
func measuresItsProcessorTime(ctx context.Context, server *program.Server) error {
	const rounding = 0.1

	asked := time.Now()

	first, err := processorTimeOf(ctx, server)
	if err != nil {
		return err
	}

	return askUntilRight(ctx, func() error {
		answers := atOnce(50, func() api.Answer {
			return api.Client{Address: server.Address}.Get(ctx, countries+"FR")
		})

		last, err := processorTimeOf(ctx, server)
		if err = errors.Join(err, allAnswered(answers)); err != nil {
			return err
		}

		most := time.Since(asked).Seconds()*float64(runtime.NumCPU()) + rounding
		if last <= first || last-first > most {
			return fmt.Errorf("the processor time goes from %g s to %g s, expected %g s more at most", first, last, most)
		}

		return nil
	})
}

func processorTimeOf(ctx context.Context, server *program.Server) (float64, error) {
	var seconds float64

	err := askUntilRight(ctx, func() error {
		page, err := metrics.Read(ctx, server.Metrics)
		if err != nil {
			return err
		}

		seconds, err = page.Value("process_cpu_seconds_total", nil)

		return err
	})

	return seconds, err
}
