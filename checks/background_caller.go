package checks

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

// backgroundCaller is a server of the witness that calls services in its background work.
type backgroundCaller struct {
	projectServer

	services []*calledService
}

func onBackgroundCalls(
	count int, run func(context.Context, backgroundCaller) error,
) func(context.Context, Witness) error {
	return func(ctx context.Context, witness Witness) error {
		services, hosts := startCalledServices(count)
		defer closeAll(services)

		return onWitnessIn("background-calls", onSQLiteProject(func(ctx context.Context, own project) error {
			return own.withServer(ctx, privateHosts(hosts...), func(ctx context.Context, server projectServer) error {
				return run(ctx, backgroundCaller{server, services})
			})
		}))(ctx, witness)
	}
}

// requestedCall is what a request asks for: a job makes the call later.
type requestedCall struct {
	method, url string
	// nextURL is called after the first one, in the same job.
	nextURL string
	key     string
	isLong  bool
	// keepsEachAnswer makes another try call only the services that did not answer yet.
	keepsEachAnswer bool
}

func (c backgroundCaller) request(ctx context.Context, call requestedCall) (string, error) {
	var created struct {
		ID string `json:"id"`
	}

	err := c.client.Post(ctx, callsAddress, "{"+strings.Join([]string{
		field("method", call.method), field("url", call.url), field("nextUrl", call.nextURL),
		field("idempotencyKey", call.key), quoted("isLong") + ":" + strconv.FormatBool(call.isLong),
		quoted("keepsEachAnswer") + ":" + strconv.FormatBool(call.keepsEachAnswer),
	}, ",")+"}").Read(http.StatusCreated, &created)

	return created.ID, err
}

// answersView is what the witness kept of the answers to one requested call.
type answersView struct {
	Count int `json:"count"`
	Bytes int `json:"bytes"`
}

func (c backgroundCaller) hasAnswers(ctx context.Context, id string, expected answersView) error {
	var found answersView

	answer := c.client.Get(ctx, "/v1/answers/"+id)

	err := answer.Read(http.StatusOK, &found)
	if err == nil && found != expected {
		err = answer.Wrong("expected %+v", expected)
	}

	return err
}

func (c backgroundCaller) waitForAnswers(ctx context.Context, id string, expected answersView) error {
	return askUntilRight(ctx, func() error { return c.hasAnswers(ctx, id, expected) })
}

// callAndWait is for services that give an empty body.
func (c backgroundCaller) callAndWait(ctx context.Context, call requestedCall) error {
	id, err := c.request(ctx, call)
	if err != nil {
		return err
	}

	return c.waitForAnswers(ctx, id, answersView{Count: 1})
}

func (c receivedCall) key() string { return c.headers.Get("Idempotency-Key") }

func (s *calledService) waitForCalls(ctx context.Context, least int) error {
	return askUntilRight(ctx, func() error {
		if count := len(s.calls()); count < least {
			return fmt.Errorf("the service received %d calls, expected %d", count, least)
		}

		return nil
	})
}

// receivedTwoCallsWithKeys wants two calls, and this number of different values in their Idempotency-Key.
func (s *calledService) receivedTwoCallsWithKeys(expected int) error {
	if err := s.receivedExactly(2); err != nil {
		return err
	}

	keys := map[string]bool{}
	for _, call := range s.calls() {
		keys[call.key()] = true
	}

	if keys[""] || len(keys) != expected {
		return fmt.Errorf("two calls have the keys %q, expected %d", slices.Collect(maps.Keys(keys)), expected)
	}

	return nil
}

// wasCalledAgainAfter compares the first two calls.
func (s *calledService) wasCalledAgainAfter(least time.Duration) error {
	if err := s.receivedExactly(2); err != nil {
		return err
	}

	calls := s.calls()
	if waited := calls[1].at.Sub(calls[0].at); waited < least {
		return fmt.Errorf("the second call came after %s, expected at least %s", waited, least)
	}

	return nil
}
