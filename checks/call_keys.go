package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
)

func keepsTheKeyOfACall(ctx context.Context, caller backgroundCaller) error {
	first, second, calledTwice := caller.services[0], caller.services[1], caller.services[2]
	second.willAnswerStatuses(http.StatusInternalServerError, http.StatusOK)

	return caller.whileWorkerRuns(ctx, func() error {
		err := caller.callAndWait(ctx, requestedCall{method: http.MethodPost, url: first.URL, nextURL: second.URL})
		if err != nil {
			return err
		}

		if err = errors.Join(first.receivedTwoCallsWithKeys(1), second.receivedTwoCallsWithKeys(1)); err != nil {
			return fmt.Errorf("two tries of one job: %w", err)
		}

		err = caller.callAndWait(ctx, requestedCall{
			method: http.MethodPatch, url: calledTwice.URL, nextURL: calledTwice.URL,
		})
		if err = errors.Join(err, calledTwice.receivedTwoCallsWithKeys(2)); err != nil {
			return fmt.Errorf("two calls of one try: %w", err)
		}

		return errors.Join(caller.keepsTheKeyOfTheProject(ctx), caller.givesAnotherJobAnotherKey(ctx))
	})
}

func givesNoKeyToARead(ctx context.Context, caller backgroundCaller) error {
	service := caller.services[0]

	return caller.whileWorkerRuns(ctx, func() error {
		err := caller.callAndWait(ctx, requestedCall{method: http.MethodGet, url: service.URL})
		if err != nil {
			return err
		}

		if key := service.calls()[0].key(); key != "" {
			return fmt.Errorf("the service received a GET with the key %q", key)
		}

		return nil
	})
}

func (c backgroundCaller) keepsTheKeyOfTheProject(ctx context.Context) error {
	service := c.services[0]

	err := c.callAndWait(ctx, requestedCall{method: http.MethodPost, url: service.URL, key: "charge-1"})
	if err != nil {
		return err
	}

	calls := service.calls()
	if key := calls[len(calls)-1].key(); key != "charge-1" {
		return fmt.Errorf("the service received the key %q, and the project gave charge-1", key)
	}

	return nil
}

func (c backgroundCaller) givesAnotherJobAnotherKey(ctx context.Context) error {
	service := c.services[1]
	before := service.calls()

	if err := c.callAndWait(ctx, requestedCall{method: http.MethodPost, url: service.URL}); err != nil {
		return err
	}

	calls := service.calls()
	if key := calls[len(calls)-1].key(); key == "" || key == before[0].key() {
		return fmt.Errorf("another job gave the key %q, expected a new one", key)
	}

	return nil
}

// countsTheCallsToEachService makes the second try begin with the second service: the first one already answered.
func countsTheCallsToEachService(ctx context.Context, caller backgroundCaller) error {
	first, second := caller.services[0], caller.services[1]
	second.willAnswerStatuses(http.StatusInternalServerError, http.StatusOK)

	return caller.whileWorkerRuns(ctx, func() error {
		id, err := caller.request(ctx, requestedCall{
			method: http.MethodPost, url: first.URL, nextURL: second.URL, keepsEachAnswer: true,
		})
		if err != nil {
			return err
		}

		return errors.Join(
			caller.waitForAnswers(ctx, id, answersView{Count: 2}),
			first.receivedExactly(1), second.receivedTwoCallsWithKeys(1),
		)
	})
}

// keepsTheKeyAfterADeath kills the worker during a call: nobody knows what the service did.
func keepsTheKeyAfterADeath(ctx context.Context, caller backgroundCaller) error {
	service := caller.services[0].willWait(longerThanAnyLimit)

	id, err := caller.request(ctx, requestedCall{method: http.MethodPost, url: service.URL})
	if err != nil {
		return err
	}

	err = caller.whileWorkerRuns(ctx, func() error { return service.waitForCalls(ctx, 1) })
	if err != nil {
		return err
	}

	service.willWait(0)

	return caller.whileWorkerRuns(ctx, func() error {
		return errors.Join(
			caller.waitForAnswers(ctx, id, answersView{Count: 1}), service.receivedTwoCallsWithKeys(1),
		)
	})
}
