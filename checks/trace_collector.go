package checks

import (
	"context"
	"fmt"
	"maps"
	"net/http/httptest"
	"slices"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/otlp"
	"github.com/orbelhq/conformance/program"
)

// traceCollector is a service of the suite that receives the traces.
type traceCollector struct {
	otlp.Receiver

	server *httptest.Server
}

func startTraceCollector() *traceCollector {
	var collector traceCollector

	collector.server = httptest.NewServer(&collector)

	return &collector
}

// settings also declares the other private services that the check needs.
func (c *traceCollector) settings(services ...string) program.Settings {
	settings := program.Settings{"OTEL_EXPORTER_OTLP_ENDPOINT": c.server.URL, "TRUSTED_PROXIES": "127.0.0.1"}

	settings["ALLOWED_PRIVATE_HOSTS"] = c.server.Listener.Addr().String()
	for _, service := range services {
		settings["ALLOWED_PRIVATE_HOSTS"] += "," + service
	}

	return settings
}

// onTracedServer gives a check a server that sends its traces, with more settings.
func onTracedServer(
	more program.Settings, run func(context.Context, *program.Server, *traceCollector) error,
) func(context.Context, Witness) error {
	return func(ctx context.Context, witness Witness) error {
		collector := startTraceCollector()
		defer collector.server.Close()

		settings := collector.settings()
		maps.Copy(settings, more)

		return onNewSQLiteServer(settings, func(ctx context.Context, server *program.Server) error {
			return run(ctx, server, collector)
		})(ctx, witness)
	}
}

// trace is what a collector received for one request.
type trace struct {
	request otlp.Span
	inside  []otlp.Span
}

// waitForTrace waits until the trace of an answer is as expected: its spans can arrive in several messages.
func (c *traceCollector) waitForTrace(
	ctx context.Context, server *program.Server, answer api.Answer, isRight func(trace) error,
) error {
	line, err := requestLine(ctx, Witness{Server: server}, answer)
	if err != nil {
		return err
	}

	return askUntilRight(ctx, func() error {
		spans, err := c.SpansOf(fmt.Sprint(line["trace_id"]))
		if err != nil {
			return err
		}

		found, err := traceIn(spans, fmt.Sprint(line["span_id"]))
		if err != nil {
			return err
		}

		return isRight(found)
	})
}

// traceIn finds the request, and refuses a span that hangs from nothing.
func traceIn(spans []otlp.Span, request string) (trace, error) {
	isRequest := func(span otlp.Span) bool { return span.ID == request }

	place := slices.IndexFunc(spans, isRequest)
	if place < 0 || spans[place].Kind != otlp.Server {
		return trace{}, fmt.Errorf("no SERVER span is the request %s, among %d spans", request, len(spans))
	}

	found := trace{spans[place], slices.DeleteFunc(slices.Clone(spans), isRequest)}

	for _, span := range found.inside {
		if !slices.ContainsFunc(spans, func(parent otlp.Span) bool { return parent.ID == span.Parent }) {
			return trace{}, fmt.Errorf("the span %q has a parent that was not sent, %q", span.Name, span.Parent)
		}
	}

	return found, nil
}

// count says how many spans of the inside are like this.
func (t trace) count(isLike func(otlp.Span) bool) int {
	found := 0

	for _, span := range t.inside {
		if isLike(span) {
			found++
		}
	}

	return found
}
