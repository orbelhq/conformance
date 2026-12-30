package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/orbelhq/conformance/api"
)

// repeatsSafeCalls also checks that the number that the project gave stays the same.
func repeatsSafeCalls(ctx context.Context, server callingServer) error {
	const key = "charge-1"

	asked := []struct {
		method, key string
		calls       int
	}{
		{http.MethodGet, "", 3}, {http.MethodHead, "", 3}, {http.MethodPut, "", 3}, {http.MethodDelete, "", 3},
		{http.MethodPost, "", 1}, {http.MethodPatch, "", 1},
		{http.MethodPost, key, 3}, {http.MethodPatch, key, 3},
	}

	var failures []error

	for number, one := range asked {
		service := server.services[number].willAnswerStatuses(http.StatusServiceUnavailable)
		call := serviceCall{method: one.method}

		if one.key != "" {
			call.headers = map[string]string{"Idempotency-Key": one.key}
		}

		failures = append(failures, isServiceUnavailable(server.ask(ctx, service, call)))

		if err := errors.Join(service.receivedExactly(one.calls), service.receivedLast(call)); err != nil {
			failures = append(failures, errors.New(one.method+" "+one.key), err)
		}
	}

	return errors.Join(failures...)
}

// isServiceUnavailable is the answer of the core when a service did nothing.
func isServiceUnavailable(answer api.Answer) error {
	if err := answer.RefusesWith(http.StatusServiceUnavailable, "service_unavailable"); err != nil {
		return err
	}

	return answer.CheckHeader("Retry-After", "30")
}

// repeatsUsefulCalls first gets an answer: some clients repeat by themselves a call on a connection that they keep.
func repeatsUsefulCalls(ctx context.Context, server callingServer) error {
	calls := map[int]int{
		http.StatusTooManyRequests: 3, http.StatusBadGateway: 3, http.StatusServiceUnavailable: 3,
		http.StatusGatewayTimeout: 3, http.StatusInternalServerError: 1, http.StatusBadRequest: 1,
		http.StatusUnauthorized: 1, http.StatusNotFound: 1, http.StatusConflict: 1,
		lostAnswer: 1,
	}
	number := 0

	var failures []error

	for status, expected := range calls {
		service := server.services[number].willAnswerStatuses(http.StatusOK, status)
		number++

		first := server.ask(ctx, service, serviceCall{method: http.MethodGet}).Is(http.StatusOK)
		second := server.ask(ctx, service, serviceCall{method: http.MethodGet}).Failure()

		if err := errors.Join(first, second, service.receivedExactly(1+expected)); err != nil {
			failures = append(failures, fmt.Errorf("the service answered %d: %w", status, err))
		}
	}

	return errors.Join(failures...)
}

func stopsAtTheFirstSuccess(ctx context.Context, server callingServer) error {
	service := server.services[0].willAnswerStatuses(http.StatusServiceUnavailable, http.StatusOK)

	return errors.Join(
		server.ask(ctx, service, serviceCall{method: http.MethodGet}).Is(http.StatusOK),
		service.receivedExactly(2),
	)
}
