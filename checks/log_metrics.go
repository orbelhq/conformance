package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/metrics"
	"github.com/orbelhq/conformance/program"
)

func logMetrics() []Check {
	return []Check{
		{Says: "counts the lines that it writes in its logs",
			Rules: []string{"O18", "O20"}, Step: 9, Run: onNewSQLiteServer(nil, countsWrittenLines)},
		{Says: "counts the lines that it loses when nobody reads its logs",
			Rules: []string{"O14", "O18"}, Step: 9, Run: countsLostLines(program.Blocked)},
		{Says: "counts the lines that it loses when the reader of its logs left",
			Rules: []string{"O14", "O18"}, Step: 9, Run: countsLostLines(program.Closed)},
		{Says: "counts the lines that it loses when the disk of its logs is full",
			Rules: []string{"O14", "O18"}, Step: 9, Run: countsLostLines(program.Full)},
	}
}

// countsWrittenLines waits first: the last lines of the start can come after the first answer.
func countsWrittenLines(ctx context.Context, server *program.Server) error {
	const requests = 60

	time.Sleep(quietTime)

	before, err := metrics.Read(ctx, server.Metrics)
	if err != nil {
		return err
	}

	client := api.Client{Address: server.Address}

	answers := atOnce(requests, func() api.Answer { return client.Post(ctx, remarks, `{"text":"hello"}`) })
	if _, err := countOf(answers, http.StatusNoContent); err != nil {
		return err
	}

	// A remark is one line of each level, and the line of the request is one more at the level info.
	return askUntilRight(ctx, func() error {
		after, err := metrics.Read(ctx, server.Metrics)

		return errors.Join(
			err,
			countsMoreLines(before, after, map[string]float64{
				"debug": 0, "info": 2 * requests, "warn": requests, "error": requests,
			}),
		)
	})
}

// countsMoreLines expects this number of new lines for each level, and none that is lost.
func countsMoreLines(before, after metrics.Page, expected map[string]float64) error {
	var failures []error

	for level, more := range expected {
		labels := metrics.Labels{"level": level}
		first, err := before.Value("orbel_log_lines_total", labels)

		failures = append(
			failures,
			err,
			after.Is(first+more, "orbel_log_lines_total", labels),
			after.Is(0, "orbel_log_dropped_total", labels),
		)
	}

	return errors.Join(failures...)
}

func countsLostLines(broken program.BrokenOutput) func(context.Context, Witness) error {
	return func(ctx context.Context, witness Witness) error {
		server, err := witness.Program.ServeInto(ctx, broken)
		if err != nil {
			return err
		}

		return errors.Join(fillsItsLogs(ctx, server), server.Kill())
	}
}

// fillsItsLogs goes on until a line is lost: no rule says how many lines a core keeps, only that their number has a
// limit. A round writes about one megabyte.
func fillsItsLogs(ctx context.Context, server *program.Server) error {
	const rounds = 20

	client := api.Client{Address: server.Address}

	for range rounds {
		if err := answersQuickly(ctx, client); err != nil {
			return err
		}

		page, err := metrics.Read(ctx, server.Metrics)
		if err != nil {
			return err
		}

		if lost, err := page.Value("orbel_log_dropped_total", metrics.Labels{"level": "info"}); err != nil || lost > 0 {
			return err
		}
	}

	return fmt.Errorf("no line is lost after %d requests, and nobody read them", rounds*enoughLines)
}
