package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/orbelhq/conformance/program"
)

func backgroundCalls() []Check {
	return []Check{
		{Says: "gives a call of a background job the same Idempotency-Key at each try",
			Rules: []string{"V6", "F7", "B22"}, Step: 10, Run: onBackgroundCalls(3, keepsTheKeyOfACall)},
		{Says: "counts the calls of a job for each service, whatever the other ones that it calls",
			Rules: []string{"V6"}, Step: 10, Run: onBackgroundCalls(2, countsTheCallsToEachService)},
		{Says: "gives a call the same Idempotency-Key after the death of a worker",
			Rules: []string{"V6", "F7"}, Step: 10, Run: onBackgroundCalls(1, keepsTheKeyAfterADeath)},
		{Says: "calls a service once for each try of a job",
			Rules: []string{"B23", "F9"}, Step: 10, Run: onBackgroundCalls(12, callsOnceForEachTry)},
		{Says: "waits as long as the service asks before another try",
			Rules: []string{"F9"}, Step: 10, Run: onBackgroundCalls(1, waitsAsTheServiceAsks)},
		{Says: "sets aside at once the job that a service refuses, and tries the others again",
			Rules: []string{"F9", "F10", "F11"}, Step: 10, Run: onBackgroundCalls(13, setsRefusedCallsAside)},
		{Says: "gives a call of a background job the time and the size that the project asks",
			Rules: []string{"B40"}, Step: 10, Run: onBackgroundCalls(3, givesMoreToLongCalls)},
		{Says: "keeps the jobs of a service that it no longer calls until the end of the pause",
			Rules: []string{"B25", "F9"}, Step: 10, Run: onBackgroundCalls(1, waitsForTheEndOfThePause)},
	}
}

// callsOnceForEachTry counts the tries with a first service, which works. The second one already answered a call: some
// clients repeat by themselves a call on a connection that they keep.
func callsOnceForEachTry(ctx context.Context, caller backgroundCaller) error {
	methods := []string{http.MethodGet, http.MethodPost}
	failures := []int{http.StatusBadGateway, http.StatusServiceUnavailable, lostAnswer}

	return caller.whileWorkerRuns(ctx, func() error {
		for number := range len(methods) * len(failures) {
			method, failure := methods[number%len(methods)], failures[number/len(methods)]

			if err := caller.triesTwice(ctx, caller.services[2*number:], method, failure); err != nil {
				return fmt.Errorf("%s, when the service answers %d: %w", method, failure, err)
			}
		}

		return nil
	})
}

func (c backgroundCaller) triesTwice(ctx context.Context, services []*calledService, method string, failure int) error {
	counting, failing := services[0], services[1].willAnswerStatuses(http.StatusOK, failure, http.StatusOK)

	if err := c.callAndWait(ctx, requestedCall{method: method, url: failing.URL}); err != nil {
		return err
	}

	err := c.callAndWait(ctx, requestedCall{method: method, url: counting.URL, nextURL: failing.URL})

	return errors.Join(err, counting.receivedExactly(2), failing.receivedExactly(3))
}

func waitsAsTheServiceAsks(ctx context.Context, caller backgroundCaller) error {
	service := caller.services[0].willAnswerStatuses(http.StatusServiceUnavailable, http.StatusOK).willAskToWait("4")

	return caller.whileWorkerRuns(ctx, func() error {
		if err := caller.callAndWait(ctx, requestedCall{method: http.MethodPost, url: service.URL}); err != nil {
			return err
		}

		return service.wasCalledAgainAfter(4 * time.Second)
	})
}

func setsRefusedCallsAside(ctx context.Context, caller backgroundCaller) error {
	const refusals = 2

	for number, status := range []int{
		http.StatusBadRequest, http.StatusUnprocessableEntity,
		http.StatusUnauthorized, http.StatusPaymentRequired, http.StatusForbidden, http.StatusNotFound,
		http.StatusConflict, http.StatusGone, http.StatusTooManyRequests, http.StatusFound,
		http.StatusInternalServerError, http.StatusGatewayTimeout, lostAnswer,
	} {
		service := caller.services[number].willAnswerStatuses(status, http.StatusOK)
		if _, err := caller.request(ctx, requestedCall{method: http.MethodPost, url: service.URL}); err != nil {
			return err
		}
	}

	refused, failed := caller.services[:refusals], caller.services[refusals:]

	return caller.whileWorkerRuns(ctx, func() error {
		if err := areCalledTwice(ctx, failed); err != nil {
			return err
		}

		err := errors.Join(
			sleep(ctx, quietTime), caller.showsJobsOf(ctx, "SendCall"),
			refused[0].receivedExactly(1), refused[1].receivedExactly(1), caller.succeeds(ctx, program.RetryJobs),
		)
		if err != nil {
			return err
		}

		return areCalledTwice(ctx, refused)
	})
}

// areCalledTwice also wants the same key in both calls.
func areCalledTwice(ctx context.Context, services []*calledService) error {
	for number, service := range services {
		if err := errors.Join(service.waitForCalls(ctx, 2), service.receivedTwoCallsWithKeys(1)); err != nil {
			return fmt.Errorf("the service %d of %d: %w", number+1, len(services), err)
		}
	}

	return nil
}

// givesMoreToLongCalls asks for 30 seconds and 3 MB in two jobs, and for nothing in another one. No rule says whether
// an answer that is too large is asked again.
func givesMoreToLongCalls(ctx context.Context, caller backgroundCaller) error {
	const megabyte = 1 << 20

	long := caller.services[0].willAnswerBody(strings.Repeat("a", 2*megabyte)).willWait(12 * time.Second)
	tooLong := caller.services[1].willAnswerBody(strings.Repeat("a", 3*megabyte+1))
	usual := caller.services[2].willAnswerBody(strings.Repeat("a", megabyte+1))

	kept, err := caller.request(ctx, requestedCall{method: http.MethodPost, url: long.URL, isLong: true})
	refused, refusedErr := caller.request(ctx, requestedCall{method: http.MethodPost, url: tooLong.URL, isLong: true})
	other, otherErr := caller.request(ctx, requestedCall{method: http.MethodPost, url: usual.URL})

	if err = errors.Join(err, refusedErr, otherErr); err != nil {
		return err
	}

	return caller.whileWorkerRuns(ctx, func() error {
		err := errors.Join(
			caller.waitForAnswers(ctx, kept, answersView{1, 2 * megabyte}),
			tooLong.waitForCalls(ctx, 1), usual.waitForCalls(ctx, 1), sleep(ctx, quietTime),
		)

		return errors.Join(
			err, long.receivedExactly(1),
			caller.hasAnswers(ctx, refused, answersView{}), caller.hasAnswers(ctx, other, answersView{}),
		)
	})
}

func waitsForTheEndOfThePause(ctx context.Context, caller backgroundCaller) error {
	service := caller.services[0].willAnswerStatuses(http.StatusInternalServerError)

	var asked []string

	for range failuresBeforePause {
		id, err := caller.request(ctx, requestedCall{method: http.MethodPost, url: service.URL})
		if err != nil {
			return err
		}

		asked = append(asked, id)
	}

	return caller.whileWorkerRuns(ctx, func() error {
		err := service.waitForCalls(ctx, failuresBeforePause)

		service.willAnswerStatuses(http.StatusOK)

		err = errors.Join(err, sleep(ctx, callPause-5*time.Second), service.receivedExactly(failuresBeforePause))
		if err != nil {
			return err
		}

		for _, id := range asked {
			if err := caller.waitForAnswers(ctx, id, answersView{Count: 1}); err != nil {
				return err
			}
		}

		return service.receivedExactly(2 * failuresBeforePause)
	})
}
