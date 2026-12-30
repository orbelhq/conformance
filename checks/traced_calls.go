package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/otlp"
	"github.com/orbelhq/conformance/program"
)

func tracedCalls() []Check {
	return []Check{
		{Says: "shows each SQL access of a request in its trace",
			Rules: []string{"O22"}, Step: 9, Run: onTracedServer(nil, tracesStatements)},
		{Says: "shows each outgoing call of a request in its trace, and gives the trace to the service",
			Rules: []string{"O22", "O10"}, Step: 9, Run: tracesAnOutgoingCall},
	}
}

func isStatement(span otlp.Span) bool {
	return span.Kind == otlp.Client && span.Has("db.system.name")
}

func isOutgoingCall(span otlp.Span) bool {
	return span.Kind == otlp.Client && span.Has("http.request.method")
}

func tracesStatements(ctx context.Context, server *program.Server, collector *traceCollector) error {
	client := api.Client{Address: server.Address}

	address, _, err := register(ctx, client)
	if err != nil {
		return err
	}

	read, saved := client.Get(ctx, address), client.Post(ctx, address+"/units", `{"units":"one"}`)

	return errors.Join(
		read.Is(http.StatusOK),
		saved.Is(http.StatusNoContent),
		collector.waitForTrace(ctx, server, read, showsStatements(1)),
		collector.waitForTrace(ctx, server, saved, showsStatements(2)),
	)
}

func showsStatements(least int) func(trace) error {
	return func(sent trace) error {
		if count := sent.count(isStatement); count < least {
			return fmt.Errorf("%d spans are an SQL access, expected at least %d", count, least)
		}

		if count := sent.count(isOutgoingCall); count != 0 {
			return fmt.Errorf("%d spans are an outgoing call, and the action has none", count)
		}

		return nil
	}
}

// tracesAnOutgoingCall puts values in the address of the service: they must not be in the trace.
func tracesAnOutgoingCall(ctx context.Context, witness Witness) error {
	var received atomic.Value

	friend := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, request *http.Request) {
		received.Store(request.Header.Get("traceparent"))
	}))
	defer friend.Close()

	collector := startTraceCollector()
	defer collector.server.Close()

	return onNewSQLiteServer(
		collector.settings(friend.Listener.Addr().String()),
		func(ctx context.Context, server *program.Server) error {
			client := api.Client{Address: server.Address}

			address, _, err := register(ctx, client)
			if err != nil {
				return err
			}

			called := client.Post(ctx, address+"/calls", "{"+field("url", friend.URL+"/pay?token=zebra")+"}")
			if err := called.Is(http.StatusNoContent); err != nil {
				return err
			}

			parent := fmt.Sprint(received.Load())

			return errors.Join(
				collector.waitForTrace(ctx, server, called, func(sent trace) error { return showsTheCall(sent, parent) }),
				hasNothingPrivate(collector.Text()),
			)
		},
	)(ctx, witness)
}

// showsTheCall also looks for the span that the service received as its parent.
func showsTheCall(sent trace, traceparent string) error {
	if count := sent.count(isOutgoingCall); count != 1 {
		return fmt.Errorf("%d spans are an outgoing call, expected 1", count)
	}

	isParent := func(span otlp.Span) bool {
		return strings.HasPrefix(traceparent, "00-"+span.Trace+"-"+span.ID+"-")
	}

	if !slices.ContainsFunc(append(sent.inside, sent.request), isParent) {
		return fmt.Errorf("the service received the traceparent %q, and no span of the trace is this one", traceparent)
	}

	return nil
}
