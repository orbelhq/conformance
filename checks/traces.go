package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/otlp"
	"github.com/orbelhq/conformance/program"
)

func traces() []Check {
	return []Check{
		{Says: "sends the trace of each request, whatever its caller asks about the recording",
			Rules: []string{"O22", "O10"}, Step: 9, Run: onTracedServer(nil, sendsEachRequest)},
		{Says: "shows each step of a request in its trace",
			Rules: []string{"O22"}, Step: 9, Run: tracesEachStep},
		{Says: "sends no parameter and no value in its traces, and not where the caller is",
			Rules: []string{"O22", "O24"}, Step: 9, Run: onTracedServer(nil, tracesNoValue)},
		{Says: "sends no trace without OTEL_EXPORTER_OTLP_ENDPOINT",
			Rules: []string{"O22"}, Step: 9, Run: sendsNoTraceUnasked},
	}
}

func sendsEachRequest(ctx context.Context, server *program.Server, collector *traceCollector) error {
	return checkEach(map[string]struct{ sent, parent string }{
		"asked to record":     {"00-" + givenTrace + "-" + givenSpan + "-01", givenSpan},
		"asked not to record": {"00-" + strings.Repeat("a", 32) + "-" + givenSpan + "-00", givenSpan},
		"with a wrong trace":  {"none", ""},
	}, func(caller struct{ sent, parent string }) error {
		answer := api.Client{Address: server.Address}.Send(ctx, api.Request{
			Method: http.MethodGet, Path: countries + "FR", Headers: map[string]string{"traceparent": caller.sent},
		})

		return collector.waitForTrace(ctx, server, answer, func(sent trace) error {
			if sent.request.Parent != caller.parent {
				return fmt.Errorf("the parent of the request is %q, expected %q", sent.request.Parent, caller.parent)
			}

			return nil
		})
	})
}

// tracesEachStep asks for an action that takes time, on a route that has guards, middlewares and a limit.
func tracesEachStep(ctx context.Context, witness Witness) error {
	collector := startTraceCollector()
	defer collector.server.Close()

	return onCheckpointServer(collector.settings(), func(ctx context.Context, server checkpointServer) error {
		answer := server.post(ctx, slowCheckpoints, slowBody)

		return errors.Join(
			answer.Is(http.StatusNoContent),
			collector.waitForTrace(ctx, server.process, answer, showsEachStep),
		)
	})(ctx, witness)
}

func showsEachStep(sent trace) error {
	for _, step := range stepNames() {
		isStep := func(span otlp.Span) bool { return isNamedAfter(span, step) }
		if sent.count(isStep) == 0 {
			return fmt.Errorf("no span is the step %s", step)
		}
	}

	if sent.count(func(span otlp.Span) bool {
		return isNamedAfter(span, "action") && span.End >= span.Start+uint64(slowPart)
	}) != 1 {
		return fmt.Errorf("no span of the action lasts %s", slowPart)
	}

	return nil
}

// isNamedAfter accepts a prefix before the name of the step: the rules do not say the whole name of the span.
func isNamedAfter(span otlp.Span, step string) bool {
	return span.Name == step || strings.HasSuffix(span.Name, "."+step)
}

// tracesNoValue also gives a value to the database, with the last request.
func tracesNoValue(ctx context.Context, server *program.Server, collector *traceCollector) error {
	client := api.Client{Address: server.Address}

	requests := append(requestsWithPrivateHeaders(), api.Request{
		Method: http.MethodPost, Path: parcels, Body: parcelBody(field("label", "label-zebra")),
	})
	for _, request := range requests {
		answer := client.Send(ctx, request)
		if err := collector.waitForTrace(ctx, server, answer, func(trace) error { return nil }); err != nil {
			return fmt.Errorf("%s %s: %w", request.Method, request.Path, err)
		}
	}

	return hasNothingPrivate(collector.Text())
}

// sendsNoTraceUnasked listens where the libraries of OpenTelemetry send by themselves, when nobody tells them where:
// one port is for gRPC, the other one for HTTP.
func sendsNoTraceUnasked(ctx context.Context, witness Witness) error {
	var usual []*privateService

	for _, address := range []string{"127.0.0.1:4317", "127.0.0.1:4318"} {
		service, err := startPrivateServiceOn(ctx, address)
		if err != nil {
			return err
		}
		defer service.server.Close()

		usual = append(usual, service)
	}

	return onNewSQLiteServer(nil, func(ctx context.Context, server *program.Server) error {
		client := api.Client{Address: server.Address}
		last := client.Get(ctx, countries+"FR")

		return errors.Join(
			last.Is(http.StatusOK), server.AskToStop(), endsBackgroundWork(ctx, server, last),
			usual[0].receivedNothing(), usual[1].receivedNothing(),
		)
	})(ctx, witness)
}

// sendsItsLastTrace works on a server that ends at once: during the 5 seconds of notice, a core that empties nothing
// could send its traces by chance.
func sendsItsLastTrace(ctx context.Context, server *program.Server, collector *traceCollector) error {
	last := api.Client{Address: server.Address}.Get(ctx, countries+"FR")

	line, err := requestLine(ctx, Witness{Server: server}, last)
	if err != nil {
		return err
	}

	err = stopsAtOnce(ctx, server)
	if err != nil {
		return err
	}

	spans, err := collector.SpansOf(fmt.Sprint(line["trace_id"]))
	if err == nil {
		_, err = traceIn(spans, fmt.Sprint(line["span_id"]))
	}

	return err
}
