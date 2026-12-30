package checks

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

const (
	callLimit       = 10 * time.Second
	connectionLimit = 3 * time.Second
	// longCallLimit is what the route `/v1/long-calls` accepts.
	longCallLimit = 20 * time.Second
	// callMargin is for the machine, and for the time that the core needs to answer.
	callMargin         = 1500 * time.Millisecond
	longerThanAnyLimit = time.Minute
)

func callLimits() []Check {
	return []Check{
		{Says: "calls a service again when it can be done without danger, twice at most",
			Rules: []string{"B22"}, Step: 10, Run: onCallingServer(8, repeatsSafeCalls)},
		{Says: "calls a service again after a 429, 502, 503 or 504, and not after another answer or a lost one",
			Rules: []string{"B22"}, Step: 10, Run: onCallingServer(10, repeatsUsefulCalls)},
		{Says: "stops calling a service again once it answers",
			Rules: []string{"B22"}, Step: 10, Run: onCallingServer(1, stopsAtTheFirstSuccess)},
		{Says: "gives 10 seconds to a call during a request, with the calls that repeat it",
			Rules: []string{"B21"}, Step: 10, Run: onCallingServer(2, limitsTheTimeOfCalls)},
		{Says: "gives 3 seconds to a service to accept a connection, and tries again when it can",
			Rules: []string{"B21", "B22"}, Step: 10, Run: limitsTheTimeToConnect},
		{Says: "gives more time to the calls of a route that asks for it",
			Rules: []string{"B21", "P22"}, Step: 10, Run: onCallingServer(1, givesMoreTimeToARoute)},
	}
}

func sleep(ctx context.Context, wait time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(wait):
		return nil
	}
}

// answersBetween measures how long the witness takes to answer.
func answersBetween(least, most time.Duration, ask func() api.Answer) (api.Answer, error) {
	asked := time.Now()
	answer := ask()

	if waited := time.Since(asked); waited < least || waited > most {
		return answer, answer.Wrong("the answer took %s, expected between %s and %s", waited, least, most)
	}

	return answer, answer.Failure()
}

// limitsTheTimeOfCalls asks a service that never answers, then one that needs 4 seconds to say that it cannot.
func limitsTheTimeOfCalls(ctx context.Context, server callingServer) error {
	const slowAnswer = 4 * time.Second

	silent := server.services[0].willWait(longerThanAnyLimit)
	slow := server.services[1].willAnswerStatuses(http.StatusServiceUnavailable).willWait(slowAnswer)

	first, firstErr := answersBetween(callLimit-callMargin, callLimit+callMargin, func() api.Answer {
		return server.ask(ctx, silent, serviceCall{method: http.MethodPost})
	})
	second, secondErr := answersBetween(slowAnswer, callLimit+callMargin, func() api.Answer {
		return server.ask(ctx, slow, serviceCall{method: http.MethodGet})
	})

	return errors.Join(firstErr, isInternalError(first), secondErr, second.Failure())
}

func givesMoreTimeToARoute(ctx context.Context, server callingServer) error {
	silent := server.services[0].willWait(longerThanAnyLimit)

	answer, err := answersBetween(callLimit+callMargin, longCallLimit+callMargin, func() api.Answer {
		return server.client.Post(ctx, longCallsAddress, serviceCall{method: http.MethodPost}.to(silent.URL))
	})

	return errors.Join(err, isInternalError(answer))
}

// limitsTheTimeToConnect calls a place where the system accepts no more connection, and refuses none.
func limitsTheTimeToConnect(ctx context.Context, witness Witness) error {
	full, err := openFullListener(ctx)
	if err != nil {
		return err
	}

	check := onWitnessIn("services", onNewSQLiteServer(
		privateHosts(full.address), func(ctx context.Context, server *program.Server) error {
			call := func(method string) func() api.Answer {
				return func() api.Answer {
					return api.Client{Address: server.Address}.Post(
						ctx, callsAddress, serviceCall{method: method}.to("http://"+full.address),
					)
				}
			}
			once, onceErr := answersBetween(connectionLimit-callMargin, connectionLimit+callMargin, call(http.MethodPost))
			again, againErr := answersBetween(2*connectionLimit-callMargin, callLimit+callMargin, call(http.MethodGet))

			return errors.Join(onceErr, isServiceUnavailable(once), againErr, isServiceUnavailable(again))
		},
	))

	return errors.Join(check(ctx, witness), full.close())
}
