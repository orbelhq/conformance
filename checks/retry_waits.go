package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/orbelhq/conformance/api"
)

func retryWaits() []Check {
	return []Check{
		{Says: "waits from 50 to 250 milliseconds, by chance, before it calls a service again",
			Rules: []string{"B22"}, Step: 10, Run: onCallingServer(10, waitsBeforeAnotherCall)},
		{Says: "waits as long as a service asks before it calls it again, when the request has this time",
			Rules: []string{"B22"}, Step: 10, Run: onCallingServer(2, waitsAsLongAsAsked)},
		{Says: "does not call a service again less than a second before the end of the time of the call",
			Rules: []string{"B22", "B21"}, Step: 10, Run: onCallingServer(1, stopsASecondBeforeTheEnd)},
		{Says: "believes the last answer to a read, and keeps the doubt of a write",
			Rules: []string{"B22"}, Step: 10, Run: onCallingServer(7, keepsTheDoubtOfAWrite)},
	}
}

// waitsBetweenCalls gives the time between each call and the next one.
func (s *calledService) waitsBetweenCalls() []time.Duration {
	var all []time.Duration

	calls := s.calls()
	for number := 1; number < len(calls); number++ {
		all = append(all, calls[number].at.Sub(calls[number-1].at))
	}

	return all
}

// waitsBeforeAnotherCall compares the first waits with each other, then the second ones: a core can wait longer the
// second time. By chance, ten waits are not all within 40 milliseconds.
func waitsBeforeAnotherCall(ctx context.Context, server callingServer) error {
	var first, second []time.Duration

	for _, service := range server.services {
		service.willAnswerStatuses(http.StatusServiceUnavailable)

		answer := server.ask(ctx, service, serviceCall{method: http.MethodGet})
		if err := errors.Join(isServiceUnavailable(answer), service.receivedExactly(3)); err != nil {
			return err
		}

		waits := service.waitsBetweenCalls()
		first, second = append(first, waits[0]), append(second, waits[1])
	}

	return errors.Join(areByChance(first), areByChance(second))
}

// areByChance gives a margin to the longest wait, for the machine. The shortest one and the middle one need none.
func areByChance(waits []time.Duration) error {
	const least, most, difference = 50 * time.Millisecond, 250 * time.Millisecond, 40 * time.Millisecond

	slices.Sort(waits)

	shortest, middle, longest := waits[0], waits[len(waits)/2], waits[len(waits)-1]
	if shortest < least || middle > most || longest > most+callMargin || longest-shortest < difference {
		return fmt.Errorf("the calls came after %s, expected from %s to %s, by chance", waits, least, most)
	}

	return nil
}

func waitsAsLongAsAsked(ctx context.Context, server callingServer) error {
	const asked = 2 * time.Second

	short := server.services[0].willAnswerStatuses(http.StatusTooManyRequests, http.StatusOK).
		willAskToWait(strconv.Itoa(int(asked.Seconds())))
	tooLong := server.services[1].willAnswerStatuses(http.StatusServiceUnavailable, http.StatusOK).
		willAskToWait(strconv.Itoa(int(callLimit.Seconds())))

	accepted, acceptedErr := answersBetween(asked, asked+callMargin, func() api.Answer {
		return server.ask(ctx, short, serviceCall{method: http.MethodGet})
	})
	refused, refusedErr := answersBetween(0, callMargin, func() api.Answer {
		return server.ask(ctx, tooLong, serviceCall{method: http.MethodGet})
	})

	return errors.Join(
		acceptedErr, accepted.Is(http.StatusOK), short.receivedExactly(2),
		refusedErr, refused.RefusesWith(http.StatusServiceUnavailable, "service_unavailable"), tooLong.receivedExactly(1),
	)
}

// stopsASecondBeforeTheEnd has a service that says no after 9.1 seconds, on the 10 of the call.
func stopsASecondBeforeTheEnd(ctx context.Context, server callingServer) error {
	service := server.services[0].willAnswerStatuses(http.StatusServiceUnavailable).willWait(9100 * time.Millisecond)

	return errors.Join(
		isServiceUnavailable(server.ask(ctx, service, serviceCall{method: http.MethodGet})), service.receivedExactly(1),
	)
}

// keepsTheDoubtOfAWrite follows the table « Services externes »: a 504 says nothing of what the service did. A 401 or a
// 503 says that it did nothing.
func keepsTheDoubtOfAWrite(ctx context.Context, server callingServer) error {
	const doubt, nothing, refusal = http.StatusGatewayTimeout, http.StatusServiceUnavailable, http.StatusUnauthorized

	read, write := serviceCall{method: http.MethodGet}, serviceCall{method: http.MethodPut}
	writeWithKey := serviceCall{method: http.MethodPost, headers: map[string]string{"Idempotency-Key": "charge-1"}}

	var failures []error

	for number, one := range []struct {
		call     serviceCall
		statuses []int
		isRight  func(api.Answer) error
	}{
		{read, []int{doubt, nothing, nothing}, isServiceUnavailable},
		{read, []int{doubt, refusal}, isServiceUnavailable},
		{read, []int{nothing, doubt, doubt}, isInternalError},
		{write, []int{doubt, nothing, nothing}, isInternalError},
		{write, []int{doubt, refusal}, isInternalError},
		{write, []int{nothing, doubt, doubt}, isInternalError},
		{writeWithKey, []int{doubt, nothing, nothing}, isInternalError},
	} {
		service := server.services[number].willAnswerStatuses(one.statuses...)

		err := errors.Join(one.isRight(server.ask(ctx, service, one.call)), service.receivedExactly(len(one.statuses)))
		if err != nil {
			failures = append(
				failures, fmt.Errorf("%s, when the service answers %d: %w", one.call.method, one.statuses, err),
			)
		}
	}

	return errors.Join(failures...)
}
