package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

func middlewares() []Check {
	return []Check{
		{Says: "goes on without a middleware that fails, and writes its failure",
			Rules: []string{"Y6"}, Step: 6, Run: onCheckpointServer(nil, goesOnWhenAMiddlewareFails)},
		{Says: "runs the action once when a middleware continues twice",
			Rules: []string{"Y6"}, Step: 6,
			Run: onCheckpointServer(nil, runsTheActionOnce("/v1/repeated-checkpoints", "RepeatingMiddleware"))},
		{Says: "goes on when a middleware never continues",
			Rules: []string{"Y6"}, Step: 6,
			Run: onCheckpointServer(nil, runsTheActionOnce("/v1/checkpoints-that-never-continue", "StoppingMiddleware"))},
		{Says: "shows a middleware the route, the caller and the headers, without those that prove who calls",
			Rules: []string{"E20"}, Step: 6, Run: onCheckpointServer(nil, showsTheRequestToAMiddleware)},
		{Says: "lets a middleware add a header, and replace none of its own",
			Rules: []string{"E20", "Y8"}, Step: 6, Run: onCheckpointServer(nil, keepsTheHeadersOfTheCore)},
	}
}

func goesOnWhenAMiddlewareFails(ctx context.Context, server checkpointServer) error {
	return checkEach(map[string]string{
		"before the action": "/v1/checkpoints-that-fail-before",
		"after the action":  "/v1/checkpoints-that-fail-after",
	}, func(address string) error {
		answer := server.post(ctx, address, done)
		if err := server.runsTheActionInsideGlobalMiddlewares(ctx, answer); err != nil {
			return err
		}

		return server.wroteTheFailureOnce(ctx, answer)
	})
}

func (s checkpointServer) runsTheActionInsideGlobalMiddlewares(ctx context.Context, answer api.Answer) error {
	return s.passesCheckpoints(
		ctx, answer, http.StatusNoContent, insideGlobalMiddlewares(http.StatusNoContent, "action")...,
	)
}

func (s checkpointServer) wroteTheFailureOnce(ctx context.Context, answer api.Answer) error {
	lines, err := s.process.Output.WaitForRequestLines(ctx, answer.RequestID)
	if err != nil {
		return err
	}

	failures := 0

	for _, line := range lines {
		if isMiddlewareFailure(line) {
			failures++
		}
	}

	if failures != 1 {
		return answer.Wrong("%d lines exception at the level error say why the middleware failed, expected 1", failures)
	}

	return nil
}

func isMiddlewareFailure(line program.Line) bool {
	return line["event.name"] == "exception" && line["level"] == "error" &&
		strings.Contains(fmt.Sprint(line["exception.message"]), "The middleware is broken.")
}

func runsTheActionOnce(address, middleware string) func(context.Context, checkpointServer) error {
	return func(ctx context.Context, server checkpointServer) error {
		return server.passesCheckpoints(
			ctx, server.post(ctx, address, done), http.StatusNoContent,
			insideGlobalMiddlewares(http.StatusNoContent, middleware, "action")...,
		)
	}
}

func showsTheRequestToAMiddleware(ctx context.Context, server checkpointServer) error {
	withHeaders := server.user.client.Send(ctx, api.Request{
		Method: http.MethodPost,
		Path:   "/v1/checkpoints-with-headers",
		Body:   done,
		Headers: map[string]string{
			"X-App-Version":       "3.2.0",
			"Authorization":       "Bearer " + server.user.token,
			"Cookie":              "theme=dark",
			"Proxy-Authorization": "Basic YWRhOnNlY3JldA==",
		},
	})
	list := server.user.send(ctx, http.MethodGet, sessions, "")

	return errors.Join(
		server.passesCheckpoints(ctx, withHeaders, http.StatusNoContent, insideGlobalMiddlewares(
			http.StatusNoContent,
			"HeaderMiddleware reads X-App-Version=3.2.0 Authorization= Cookie= Proxy-Authorization=",
			"action",
		)...),
		list.Is(http.StatusOK),
		server.sawCaller(ctx, list, sessions, checkpointUser),
	)
}

// sawCaller reads what the first global middleware wrote about a request, on an address of the core too.
func (s checkpointServer) sawCaller(ctx context.Context, answer api.Answer, route, caller string) error {
	lines, err := s.process.Output.WaitForRequestLines(ctx, answer.RequestID)
	if err != nil {
		return err
	}

	if !slices.ContainsFunc(lines, func(line program.Line) bool {
		return line["checkpoint.caller"] == caller && line["checkpoint.route"] == route
	}) {
		return answer.Wrong("no middleware saw the caller %q on the route %s: %v", caller, route, lines)
	}

	return nil
}

func keepsTheHeadersOfTheCore(ctx context.Context, server checkpointServer) error {
	answer := server.post(ctx, "/v1/checkpoints-with-headers", refused)

	return errors.Join(
		answer.RefusesWith(http.StatusConflict, "checkpoint_refused"),
		answer.CheckHeader("X-Added", "yes"),
		hasOnlyValue(answer, "Content-Type", "application/problem+json"),
		hasOnlyValue(answer, "Cache-Control", "no-store"),
		hasOnlyValue(answer, "X-Content-Type-Options", "nosniff"),
		hasOnlyValue(answer, "X-Request-Id", answer.RequestID),
	)
}

// hasOnlyValue refuses a header that a middleware added next to the one of the core.
func hasOnlyValue(answer api.Answer, name, value string) error {
	if values := answer.Headers.Values(name); len(values) != 1 || values[0] != value {
		return answer.Wrong("%s is %q, expected %q alone", name, values, value)
	}

	return nil
}
