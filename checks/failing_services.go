package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
	"github.com/orbelhq/conformance/sentry"
)

// saysThatServicesFail waits for the lines that name both services, then makes them fail again during ten seconds.
func saysThatServicesFail(ctx context.Context, server *program.Server) error {
	const moreFailures = 10

	events := map[string]string{"SENTRY_DSN": "sentry.failed", "OTEL_EXPORTER_OTLP_ENDPOINT": "otlp.failed"}

	err := checkEach(events, func(event string) error { return waitForLine(ctx, server, event, "warn") })
	if err != nil {
		return err
	}

	for range moreFailures {
		broken := api.Client{Address: server.Address}.Post(ctx, failures, `{"text":"hello"}`)
		if err = errors.Join(broken.Is(http.StatusInternalServerError), sleep(ctx, time.Second)); err != nil {
			return err
		}
	}

	if strings.Contains(server.Output.Text(), sentry.PublicKey) {
		err = errors.New("the program wrote the key of SENTRY_DSN")
	}

	return errors.Join(err, checkEach(events, func(event string) error { return isRareLine(server, event) }))
}

// isRareLine accepts two lines: the check can go over the end of a minute.
func isRareLine(server *program.Server, event string) error {
	const most = 2

	found, err := countLines(server, event, "warn")
	if err == nil && found > most {
		err = fmt.Errorf("the program wrote %d lines %s, expected one per minute at most", found, event)
	}

	return err
}
