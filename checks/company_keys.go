package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/openid"
)

// minuteToWait is for the checks that wait until the core reads the keys again.
const minuteToWait = 4 * time.Minute

// companyKeys checks how the core follows the keys of the company.
func companyKeys() []Check {
	return []Check{
		{Says: "takes the right tokens that arrive together before it knows the keys, and does not read the keys for each",
			Rules: []string{"J68"}, Step: 14, Run: onCompanyServer(takesTheFirstCompanyTokensTogether)},
		{Says: "takes the tokens of a key that the company published after the others, a minute later at most",
			Rules: []string{"J68"}, Step: 14, Limit: minuteToWait, Run: onCompanyServer(followsNewCompanyKeys)},
		{Says: "reads the keys of the company once per minute at most, however many tokens name an unknown key",
			Rules: []string{"J68"}, Step: 14, Run: onCompanyServer(readsCompanyKeysRarely)},
		{Says: "answers 503 while the company does not give its keys, and knows its users a minute later at most",
			Rules: []string{"J68"}, Step: 14, Limit: minuteToWait, Run: onCompanyServer(waitsForTheCompanyKeys)},
		{Says: "does not ask a company that fails for its keys at each request",
			Rules: []string{"J68"}, Step: 14, Run: onCompanyServer(sparesAFailingCompany)},
		{Says: "still takes the keys that it knows once the company left, and answers 503 to an unknown one",
			Rules: []string{"J68"}, Step: 14, Limit: minuteToWait, Run: onCompanyServer(keepsCompanyKeys)},
	}
}

// takesTheFirstCompanyTokensTogether accepts that a busy core asks some people to come back, and not all of them.
func takesTheFirstCompanyTokensTogether(ctx context.Context, server companyServer) error {
	const people = 40

	users := make(chan string, people)
	for number := range people {
		users <- "person-" + strconv.Itoa(number)
	}

	known := 0

	var failures []error

	for _, answer := range atOnce(people, func() api.Answer { return server.askAs(ctx, <-users) }) {
		if answer.Is(http.StatusOK) == nil {
			known++
		} else {
			failures = append(failures, isBusy(answer))
		}
	}

	if known == 0 {
		failures = append(failures, errors.New("the core knew none of the first users"))
	}

	return errors.Join(append(failures, readsAtMost(readsPerMinute, server.company.KeyReads()))...)
}

func readsAtMost(limit, reads int) error {
	if reads > limit {
		return fmt.Errorf("the core read the keys %d times, expected %d at most", reads, limit)
	}

	return nil
}

func followsNewCompanyKeys(ctx context.Context, server companyServer) error {
	err := server.knows(ctx, "ada")
	added, keyErr := server.company.AddKey(openid.RS256)

	if err = errors.Join(err, keyErr); err != nil {
		return err
	}

	return answersWithinAMinute(ctx, http.StatusOK, func() api.Answer {
		return server.askChanged(ctx, func(one *openid.Token) { one.UseKey(added) })
	})
}

// answersWithinAMinute leaves pauses: a core reads the keys once per minute at most.
func answersWithinAMinute(ctx context.Context, status int, ask func() api.Answer) error {
	const patience, pause = 70 * time.Second, 5 * time.Second

	for start := time.Now(); ; {
		err := ask().Is(status)
		if err == nil || time.Since(start) > patience {
			return err
		}

		if err = sleep(ctx, pause); err != nil {
			return err
		}
	}
}

func (s companyServer) askWithUnknownKey(ctx context.Context) api.Answer {
	return s.askChanged(ctx, func(one *openid.Token) { one.Header["kid"] = "unknown-" + randomText() })
}

// readsCompanyKeysRarely sends the tokens one after the other, then all together. A reading is two requests: where the
// keys are, then the keys.
func readsCompanyKeysRarely(ctx context.Context, server companyServer) error {
	const count = 10

	err := server.knows(ctx, "ada")
	before := server.company.Requests()
	unknown := func() api.Answer { return server.askWithUnknownKey(ctx) }

	for range count {
		err = errors.Join(err, isUnauthenticated(unknown()))
	}

	for _, answer := range atOnce(count, unknown) {
		err = errors.Join(err, isUnauthenticated(answer))
	}

	if requests := server.company.Requests() - before; requests > 2*readsPerMinute {
		err = errors.Join(err, fmt.Errorf("%d unknown keys made %d requests to the company", 2*count, requests))
	}

	return errors.Join(err, server.knows(ctx, "ada"))
}

// sparesAFailingCompany allows the three tries of a call that fails (B22), at each reading.
func sparesAFailingCompany(ctx context.Context, server companyServer) error {
	const (
		people       = 20
		triesPerCall = 3
	)

	server.company.HideKeys()

	_, err := countOf(
		atOnce(people, func() api.Answer { return server.askAs(ctx, "ada") }), http.StatusServiceUnavailable,
	)

	return errors.Join(
		err, hasNoKeys(server.askAs(ctx, "ada")), readsAtMost(triesPerCall*readsPerMinute, server.company.KeyReads()),
	)
}

func waitsForTheCompanyKeys(ctx context.Context, server companyServer) error {
	server.company.HideKeys()

	hidden := errors.Join(hasNoKeys(server.askAs(ctx, "ada")), hasNoKeys(server.askAs(ctx, "ada")),
		server.client.Get(ctx, visitorAddress).Is(http.StatusOK))

	server.company.ShowKeysAgain()

	return errors.Join(hidden, answersWithinAMinute(ctx, http.StatusOK, func() api.Answer {
		return server.askAs(ctx, "ada")
	}))
}

// keepsCompanyKeys waits for the 503: during the minute of the last reading, the core can say that no such key exists.
func keepsCompanyKeys(ctx context.Context, server companyServer) error {
	if err := server.knows(ctx, "ada"); err != nil {
		return err
	}

	server.company.Leave()

	return errors.Join(
		answersWithinAMinute(ctx, http.StatusServiceUnavailable, func() api.Answer {
			return server.askWithUnknownKey(ctx)
		}),
		hasNoKeys(server.askWithUnknownKey(ctx)), server.knows(ctx, "ada"),
	)
}
