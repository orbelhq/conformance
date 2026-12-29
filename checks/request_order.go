package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

const (
	checkpoints = "/v1/checkpoints"

	done    = `{"outcome":"done"}`
	refused = `{"outcome":"refused"}`
	failed  = `{"outcome":"failed"}`
	invalid = `{"outcome":"nothing"}`
)

func requestOrder() []Check {
	return []Check{
		{Says: "asks the global middlewares, those of the route, its guards, then the action, and goes back",
			Rules: []string{"Y3", "Y5", "Y8"}, Step: 6, Run: onCheckpointServer(nil, followsTheOrder)},
		{Says: "keeps the same order when the route writes its limit first, and mixes its middlewares and its guards",
			Rules: []string{"Y10"}, Step: 6, Run: onCheckpointServer(nil, keepsTheOrder)},
		{Says: "runs no code of the project for a request that it refuses itself",
			Rules: []string{"Y3", "Y4"}, Step: 6, Run: onCheckpointServer(nil, refusesBeforeTheProject)},
		{Says: "counts its own limit before the code of the project",
			Rules: []string{"Y3", "Y4"}, Step: 6,
			Run: onCheckpointServer(program.Settings{"REQUESTS_PER_MINUTE": "1"}, countsTheLimitBeforeTheProject)},
		{Says: "counts a request without a session in the limit of its address",
			Rules: []string{"Y4", "H18"}, Step: 6,
			Run: onCheckpointServer(program.Settings{"REQUESTS_PER_MINUTE": "2"}, countsRequestsWithoutASession)},
		{Says: "stops at the first guard that refuses, before it reads the body",
			Rules: []string{"Y3", "Y4"}, Step: 6, Run: onCheckpointServer(nil, stopsAtTheGuard)},
		{Says: "reads the body before it counts the limit of the route",
			Rules: []string{"Y3", "Y4"}, Step: 6, Run: onCheckpointServer(nil, readsTheBodyBeforeTheRouteLimit)},
		{Says: "goes back through the middlewares when the action refuses or fails",
			Rules: []string{"Y4"}, Step: 6, Run: onCheckpointServer(nil, returnsThroughTheMiddlewares)},
		{Says: "refuses to start when two files write a global middleware",
			Rules: []string{"Y5", "Y2"}, Step: 6,
			Run: refusesFaultyWitness("scattered-middlewares", startRefusal{says: []string{"iddleware", "indow", "oor"}})},
		{Says: "asks no middleware, no guard and no limit for an action that runs from the terminal",
			Rules: []string{"L26", "Y7"}, Step: 6, Run: onWitnessIn("request-order", onSQLiteProject(runsOnlyTheAction))},
	}
}

func followsTheOrder(ctx context.Context, server checkpointServer) error {
	answer := server.post(ctx, checkpoints, done)

	return errors.Join(
		server.passesCheckpoints(
			ctx, answer, http.StatusNoContent, insideRouteMiddlewares(http.StatusNoContent, "action")...,
		),
		answer.CheckHeader(outerHeader, "seen"),
		answer.CheckHeader("X-LastMiddleware", "seen"),
	)
}

// keepsTheOrder asks on a route that has a limit of one: only the request that the core can read counts.
func keepsTheOrder(ctx context.Context, server checkpointServer) error {
	send := func(body string, status int, inside ...string) error {
		return server.passesCheckpoints(
			ctx, server.post(ctx, "/v1/reordered-checkpoints", body), status, insideRouteMiddlewares(status, inside...)...,
		)
	}

	return errors.Join(
		send(invalid, http.StatusUnprocessableEntity),
		send(done, http.StatusNoContent, "action"),
		send(done, http.StatusTooManyRequests),
	)
}

func refusesBeforeTheProject(ctx context.Context, server checkpointServer) error {
	return checkEach(map[string]struct {
		answer api.Answer
		status int
	}{
		"an unknown address": {server.post(ctx, "/v1/unknown", done), http.StatusNotFound},
		"another method":     {server.user.send(ctx, http.MethodGet, checkpoints, ""), http.StatusMethodNotAllowed},
		"no session":         {server.user.client.Post(ctx, "/v1/private-checkpoints", done), http.StatusUnauthorized},
	}, func(one struct {
		answer api.Answer
		status int
	}) error {
		return errors.Join(server.passesCheckpoints(ctx, one.answer, one.status), hasNoHeader(one.answer, outerHeader))
	})
}

func hasNoHeader(answer api.Answer, name string) error {
	if value := answer.Headers.Get(name); value != "" {
		return answer.Wrong("%s is %q, expected nothing", name, value)
	}

	return nil
}

func countsTheLimitBeforeTheProject(ctx context.Context, server checkpointServer) error {
	first := server.post(ctx, checkpoints, done)
	second := server.post(ctx, checkpoints, done)

	// The minute of the core can end between the two: the user then has one more request.
	if second.Status == http.StatusNoContent {
		second = server.post(ctx, checkpoints, done)
	}

	return errors.Join(
		first.Is(http.StatusNoContent),
		server.passesCheckpoints(ctx, second, http.StatusTooManyRequests),
		hasNoHeader(second, outerHeader),
	)
}

// countsRequestsWithoutASession starts when the address has made one of its two requests of the minute, to sign in. The
// minute of the core can end between two requests: the address then has two more.
func countsRequestsWithoutASession(ctx context.Context, server checkpointServer) error {
	const most = 4

	ask := func() api.Answer { return server.user.client.Post(ctx, "/v1/private-checkpoints", done) }

	first := ask()
	if err := first.RefusesWith(http.StatusUnauthorized, "unauthenticated"); err != nil {
		return err
	}

	last := ask()
	for asked := 2; asked < most && last.Status == http.StatusUnauthorized; asked++ {
		last = ask()
	}

	if err := server.passesCheckpoints(ctx, last, http.StatusTooManyRequests); err != nil {
		return err
	}

	signIn := server.user.client.Post(ctx, sessions, "{"+field("userId", checkpointUser)+"}")
	if signIn.Status == http.StatusCreated {
		// The minute ended just before: a request without a session is not refused for the limit any more either.
		return ask().RefusesWith(http.StatusUnauthorized, "unauthenticated")
	}

	return signIn.RefusesWith(http.StatusTooManyRequests, "too_many_requests")
}

// stopsAtTheGuard asks several times on a route that has a limit of one: the refusal of a guard does not count.
func stopsAtTheGuard(ctx context.Context, server checkpointServer) error {
	const address = "/v1/refused-checkpoints"

	status, err := server.user.client.SendHeadersOnly(
		ctx, api.Request{Method: http.MethodPost, Path: address, Headers: server.user.authorization()}, megabyte/2,
	)
	if err == nil && status != http.StatusForbidden {
		err = fmt.Errorf("before the body, the status is %d, expected 403", status)
	}

	expected := insideGlobalMiddlewares(http.StatusForbidden, "RefusingGuard")
	unreadable := server.post(ctx, address, `{"outcome":`)

	return errors.Join(
		err,
		server.passesCheckpoints(ctx, unreadable, http.StatusForbidden, expected...),
		server.passesCheckpoints(ctx, server.post(ctx, address, done), http.StatusForbidden, expected...),
		unreadable.CheckHeader(outerHeader, "seen"),
	)
}

// readsTheBodyBeforeTheRouteLimit asks on a route that has a limit of one: what it cannot read does not count.
func readsTheBodyBeforeTheRouteLimit(ctx context.Context, server checkpointServer) error {
	send := func(body string, status int, inside ...string) error {
		return server.passesCheckpoints(
			ctx, server.post(ctx, "/v1/limited-checkpoints", body), status, insideGlobalMiddlewares(status, inside...)...,
		)
	}

	return errors.Join(
		send(invalid, http.StatusUnprocessableEntity),
		send(done, http.StatusNoContent, "action"),
		send(invalid, http.StatusUnprocessableEntity),
		send(done, http.StatusTooManyRequests),
	)
}

func returnsThroughTheMiddlewares(ctx context.Context, server checkpointServer) error {
	send := func(body string, status int, inside ...string) error {
		answer := server.post(ctx, checkpoints, body)

		return errors.Join(
			server.passesCheckpoints(ctx, answer, status, insideRouteMiddlewares(status, inside...)...),
			answer.CheckHeader(outerHeader, "seen"),
		)
	}

	return errors.Join(
		send(`{"outcome":`, http.StatusBadRequest),
		send(invalid, http.StatusUnprocessableEntity),
		send(refused, http.StatusConflict, "action"),
		send(failed, http.StatusInternalServerError, "action"),
	)
}

func runsOnlyTheAction(ctx context.Context, own project) error {
	if err := own.succeeds(ctx, program.Migrate); err != nil {
		return err
	}

	result, err := own.program.Run(ctx, own.settings, program.PassCheckpoint)
	if err != nil {
		return err
	}

	isAlone := strings.Contains(result.Text, `"action"`) &&
		!strings.Contains(result.Text, "Middleware") && !strings.Contains(result.Text, "Guard")
	if result.Code != 0 || !isAlone {
		return fmt.Errorf("expected the checkpoint of the action alone, code %d: %.1500s", result.Code, result.Text)
	}

	return nil
}
