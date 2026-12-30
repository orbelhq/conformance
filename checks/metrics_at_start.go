package checks

import (
	"context"
	"errors"

	"github.com/orbelhq/conformance/metrics"
	"github.com/orbelhq/conformance/program"
)

const noteEvent = "OrderNoteAdded"

func metricsAtStart() []Check {
	return []Check{
		{Says: "has its metrics at zero from the start, when their labels are known",
			Rules: []string{"O18"}, Step: 9, Run: onWitnessInJobs(onNewSQLiteServer(nil, startsAtZero))},
	}
}

// startsAtZero reads the metrics before any request, except those of the suite at /health/live.
func startsAtZero(ctx context.Context, server *program.Server) error {
	return askUntilRight(ctx, func() error {
		page, err := metrics.Read(ctx, server.Metrics)

		return errors.Join(err, isAtZero(page))
	})
}

// isAtZero expects no number for what the start itself can use: a connection, its wait, and lines of the logs.
func isAtZero(page metrics.Page) error {
	failures := []error{
		page.Is(0, "events_total", metrics.Labels{"event": noteEvent}),
		page.Is(0, "events_pending", nil),
		page.Is(0, "events_oldest_pending_seconds", nil),
		page.Is(0, "events_dead", nil),
		page.Is(0, "events_blocked_seconds", nil),
		isMeasured(page, "db_client_connection_count", metrics.Labels{"db_client_connection_state": "used"}),
		isMeasured(page, "db_client_connection_count", metrics.Labels{"db_client_connection_state": "idle"}),
		isMeasured(page, "db_client_connection_wait_time_seconds_count", nil),
	}

	for _, level := range []string{"debug", "info", "warn", "error"} {
		labels := metrics.Labels{"level": level}
		failures = append(
			failures, page.Is(0, "log_dropped_total", labels), isMeasured(page, "log_lines_total", labels),
		)
	}

	for _, step := range stepNames() {
		labels := metrics.Labels{"http_route": orders, "step": step}
		failures = append(
			failures,
			page.Is(0, "http_server_step_duration_seconds_count", labels),
			page.Is(0, "http_server_step_duration_seconds_sum", labels),
		)
	}

	return errors.Join(failures...)
}

func isMeasured(page metrics.Page, name string, labels metrics.Labels) error {
	_, err := page.Value(name, labels)

	return err
}
