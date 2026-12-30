package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/orbelhq/conformance/api"
)

const (
	// failuresBeforePause is how many failures in a row stop the calls to a service.
	failuresBeforePause = 5
	callPause           = 30 * time.Second
)

func pausedCalls() []Check {
	return []Check{
		{Says: "stops calling a service after 5 failures or lost answers in a row, and says how long to wait",
			Rules: []string{"B24", "B25"}, Step: 10, Run: onCallingServer(3, pausesTheCalls)},
		{Says: "counts as a failure of a service neither a 4xx, nor failures with a success between them",
			Rules: []string{"B24"}, Step: 10, Run: onCallingServer(3, goesOnCalling)},
		{Says: "lets one call try a service again after 30 seconds",
			Rules: []string{"B24"}, Step: 10, Run: onCallingServer(1, triesOneCall)},
		{Says: "lets the project answer by itself when a service is unavailable",
			Rules: []string{"B25"}, Step: 10, Run: onCallingServer(1, answersWithoutTheService)},
		{Says: "measures the calls to each service, and says which ones it no longer calls",
			Rules: []string{"B26", "O18"}, Step: 10, Run: onCallingServer(2, measuresTheCalls)},
	}
}

// breakDown makes a service fail as many times as needed for a pause.
func (s callingServer) breakDown(ctx context.Context, service *calledService, failure int) error {
	before := len(service.calls())

	service.willAnswerStatuses(failure)

	var failures []error
	for range failuresBeforePause {
		failures = append(failures, isInternalError(s.ask(ctx, service, serviceCall{method: http.MethodPost})))
	}

	return errors.Join(append(failures, service.receivedExactly(before+failuresBeforePause))...)
}

func pausesTheCalls(ctx context.Context, server callingServer) error {
	failures := map[string]int{"an error of the service": http.StatusInternalServerError, "a lost answer": lostAnswer}
	number := 0

	return errors.Join(
		checkEach(failures, func(failure int) error {
			broken := server.services[number]
			number++

			return errors.Join(
				server.breakDown(ctx, broken, failure),
				waitsForSeconds(25, 30, server.ask(ctx, broken, serviceCall{method: http.MethodGet})),
				broken.receivedExactly(failuresBeforePause),
			)
		}),
		server.ask(ctx, server.services[2], serviceCall{method: http.MethodGet}).Is(http.StatusOK),
	)
}

// waitsForSeconds reads what is left of a pause.
func waitsForSeconds(least, most int, answer api.Answer) error {
	if err := answer.RefusesWith(http.StatusServiceUnavailable, "service_unavailable"); err != nil {
		return err
	}

	seconds, err := strconv.Atoi(answer.Headers.Get("Retry-After"))
	if err != nil || seconds < least || seconds > most {
		return answer.Wrong("Retry-After is %q, expected %d to %d", answer.Headers.Get("Retry-After"), least, most)
	}

	return nil
}

// goesOnCalling asks with POST, which is not repeated: one request is one call.
func goesOnCalling(ctx context.Context, server callingServer) error {
	const (
		broken  = http.StatusInternalServerError
		success = http.StatusOK
	)

	var failures []error

	for number, statuses := range [][]int{
		{http.StatusNotFound}, {http.StatusTooManyRequests},
		{broken, broken, broken, broken, success, broken, broken, broken, broken, success},
	} {
		service := server.services[number].willAnswerStatuses(statuses...)
		for range 2 * failuresBeforePause {
			failures = append(failures, server.ask(ctx, service, serviceCall{method: http.MethodPost}).Failure())
		}

		if err := service.receivedExactly(2 * failuresBeforePause); err != nil {
			failures = append(failures, fmt.Errorf("a service that answers %v: %w", statuses, err))
		}
	}

	return errors.Join(failures...)
}

// triesOneCall asks 10 times at once after each pause. The first trial fails, and the second one is right.
func triesOneCall(ctx context.Context, server callingServer) error {
	service := server.services[0]
	if err := server.breakDown(ctx, service, http.StatusInternalServerError); err != nil {
		return err
	}

	service.willWait(3 * time.Second)

	for trial, status := range []int{http.StatusInternalServerError, http.StatusOK} {
		service.willAnswerStatuses(status)

		if err := server.waitForTheEndOfThePause(ctx, service); err != nil {
			return err
		}

		if err := server.oneCallPasses(ctx, service, status); err != nil {
			return err
		}

		if err := service.receivedExactly(failuresBeforePause + trial + 1); err != nil {
			return err
		}
	}

	return server.ask(ctx, service, serviceCall{method: http.MethodPost}).Is(http.StatusOK)
}

// waitForTheEndOfThePause also asks 5 seconds before the end.
func (s callingServer) waitForTheEndOfThePause(ctx context.Context, service *calledService) error {
	const last = 5 * time.Second

	if err := sleep(ctx, callPause-last); err != nil {
		return err
	}

	err := waitsForSeconds(1, 6, s.ask(ctx, service, serviceCall{method: http.MethodPost}))

	return errors.Join(err, sleep(ctx, last+time.Second))
}

func (s callingServer) oneCallPasses(ctx context.Context, service *calledService, status int) error {
	answers := atOnce(10, func() api.Answer {
		return s.ask(ctx, service, serviceCall{method: http.MethodPost})
	})

	found, err := countOf(answers, status, http.StatusServiceUnavailable)
	if err == nil && found != 1 {
		err = fmt.Errorf("%d requests called the service after a pause, expected 1", found)
	}

	return err
}

func answersWithoutTheService(ctx context.Context, server callingServer) error {
	service := server.services[0]
	if err := server.breakDown(ctx, service, http.StatusInternalServerError); err != nil {
		return err
	}

	return callView{0, "fallback"}.isIn(
		server.ask(ctx, service, serviceCall{method: http.MethodPost, hasFallback: true}),
	)
}
