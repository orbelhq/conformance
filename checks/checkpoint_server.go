package checks

import (
	"context"
	"fmt"
	"net/http"
	"slices"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

const (
	checkpointUser = "ada"
	// badgeSessions has the action `SignInWithBadge`.
	badgeSessions = "/v1/badge-sessions"
	// doorOpenings has the action `SignInWithStaffBadge`: its address says nothing of the method.
	doorOpenings           = "/v1/door-openings"
	checkpointsWithHeaders = "/v1/checkpoints-with-headers"

	// outerHeader is added by the first global middleware.
	outerHeader = "X-OuterMiddleware"
)

// checkpointServer is a running server of the witness `request-order`, with a user who is signed in. Its middlewares,
// its guards and its action each leave a checkpoint in the logs.
type checkpointServer struct {
	process *program.Server
	user    user
}

func onCheckpointServer(
	settings program.Settings,
	run func(context.Context, checkpointServer) error,
) func(context.Context, Witness) error {
	return onWitnessIn("request-order", onNewSQLiteServer(
		settings,
		func(ctx context.Context, process *program.Server) error {
			server := checkpointServer{process, user{client: api.Client{Address: process.Address}}}

			signedIn, err := server.user.withTokenOf(server.signIn(ctx, sessions))
			if err != nil {
				return err
			}

			return run(ctx, checkpointServer{process, signedIn})
		},
	))
}

// signIn opens a session at this address, which asks for no password.
func (s checkpointServer) signIn(ctx context.Context, address string) api.Answer {
	return s.user.client.Post(ctx, address, "{"+field("userId", checkpointUser)+"}")
}

func (s checkpointServer) post(ctx context.Context, address, body string) api.Answer {
	return s.user.send(ctx, http.MethodPost, address, body)
}

// passesCheckpoints checks the status of an answer, and which checkpoints its request passed, in this order.
func (s checkpointServer) passesCheckpoints(
	ctx context.Context, answer api.Answer, status int, expected ...string,
) error {
	if err := answer.Is(status); err != nil {
		return err
	}

	lines, err := s.process.Output.WaitForRequestLines(ctx, answer.RequestID)
	if err != nil {
		return err
	}

	passed := checkpointsOf(lines)
	if !slices.Equal(passed, expected) {
		return answer.Wrong("the request passed %q, expected %q", passed, expected)
	}

	if last := lines[len(lines)-1]; last["event.name"] != "http.request" {
		return answer.Wrong("the line http.request is not the last one: %v", last)
	}

	return nil
}

func checkpointsOf(lines []program.Line) []string {
	var passed []string

	for _, line := range lines {
		if line["event.name"] == "checkpoint.passed" {
			passed = append(passed, fmt.Sprint(line["checkpoint"]))
		}
	}

	return passed
}

// insideGlobalMiddlewares gives the checkpoints of the global middlewares before and after these ones.
func insideGlobalMiddlewares(status int, inside ...string) []string {
	return slices.Concat(
		[]string{"OuterMiddleware before", "InnerMiddleware before"},
		inside,
		[]string{fmt.Sprintf("InnerMiddleware after %d", status), fmt.Sprintf("OuterMiddleware after %d", status)},
	)
}

// insideRouteMiddlewares does the same for a route that has two middlewares and two guards.
func insideRouteMiddlewares(status int, inside ...string) []string {
	return insideGlobalMiddlewares(status, slices.Concat(
		[]string{"RouteMiddleware before", "LastMiddleware before", "FirstGuard", "SecondGuard"},
		inside,
		[]string{fmt.Sprintf("LastMiddleware after %d", status), fmt.Sprintf("RouteMiddleware after %d", status)},
	)...)
}
