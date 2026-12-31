package checks

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/openid"
)

// readsPerMinute allows two reads of the keys: a check can go over the end of a minute.
const readsPerMinute = 2

// publishedKeys checks how the core follows the keys of the providers.
func (s *sharedProviders) publishedKeys() []Check {
	return []Check{
		{Says: "takes every right token that arrives while it reads the keys for the first time",
			Rules: []string{"J49"}, Step: 11, Run: s.onServer(takesTheFirstTokensTogether)},
		{Says: "takes the tokens of a key that the provider published after the others, a minute later at most",
			Rules: []string{"J49"}, Step: 11, Run: s.onServer(followsNewKeys)},
		{Says: "reads the keys once per minute at most, however many tokens name an unknown key",
			Rules: []string{"J49"}, Step: 11, Run: onProviderWitness(onSQLiteProject(s.readsKeysRarely))},
		{Says: "answers 503 without the keys of Google or Apple, reads them once they are there, then keeps them",
			Rules: []string{"J49"}, Step: 11, Run: onProviderWitness(onSQLiteProject(s.waitsForHiddenKeys))},
	}
}

func takesTheFirstTokensTogether(ctx context.Context, server serverWithProviders) error {
	return errors.Join(server.signInTogether(ctx, server.onGoogle), server.signInTogether(ctx, server.onApple))
}

// signInTogether accepts that a busy core asks some people to come back, and not that they all fail.
func (s serverWithProviders) signInTogether(ctx context.Context, on func(subject string) identity) error {
	const people = 8

	tokens := make(chan string, people)

	for number := range people {
		token, err := s.receiveToken(ctx, on(fmt.Sprintf("person-%d", number)))
		if err != nil {
			return err
		}

		tokens <- token
	}

	opened, err := countOf(
		atOnce(people, func() api.Answer { return s.sendToken(ctx, <-tokens) }),
		http.StatusCreated, http.StatusServiceUnavailable,
	)
	if err == nil && opened == 0 {
		err = errors.New("none of the first tokens opened a session")
	}

	return err
}

// followsNewKeys waits: a core can have read the keys just before the new one.
func followsNewKeys(ctx context.Context, server serverWithProviders) error {
	who := server.onApple("ada")
	err := server.signInAs(ctx, who).Is(http.StatusCreated)
	added, keyErr := server.apple.AddKey()

	if err = errors.Join(err, keyErr); err != nil {
		return err
	}

	useNewKey := func(token *openid.IDToken) { token.UseKey(added) }

	return opensWithinAMinute(ctx, func() api.Answer { return server.signInWithChanged(ctx, who, useNewKey) })
}

// opensWithinAMinute leaves pauses: every try to sign in counts. A core reads the keys once per minute at most.
func opensWithinAMinute(ctx context.Context, signIn func() api.Answer) error {
	const patience, pause = 70 * time.Second, 5 * time.Second

	for start := time.Now(); ; {
		err := signIn().Is(http.StatusCreated)
		if err == nil || time.Since(start) > patience {
			return err
		}

		if err = sleep(ctx, pause); err != nil {
			return err
		}
	}
}

// readsKeysRarely is alone with the providers: they count what every server asks.
func (s *sharedProviders) readsKeysRarely(ctx context.Context, own project) error {
	return s.alone(ctx, func(providers trustedProviders) error {
		return providers.serve(keepSettings, func(ctx context.Context, server serverWithProviders) error {
			return server.onEachProvider(func(who, _ identity) error { return server.readsKeysRarelyOf(ctx, who) })
		})(ctx, own)
	})
}

// waitsForHiddenKeys is alone with the providers: nobody can read their keys meanwhile. They hide them before the
// start, when a core can read them already, and once more at the end, when the core knows them.
func (s *sharedProviders) waitsForHiddenKeys(ctx context.Context, own project) error {
	return s.alone(ctx, func(providers trustedProviders) error {
		providers.hideKeys()
		defer providers.showKeysAgain()

		return providers.serve(keepSettings, func(ctx context.Context, server serverWithProviders) error {
			hidden := server.onEachProvider(func(who, _ identity) error {
				return errors.Join(hasNoKeys(server.signInAs(ctx, who)), hasNoKeys(server.signInAs(ctx, who)))
			})

			providers.showKeysAgain()

			shown := server.onEachProvider(func(who, _ identity) error {
				return opensWithinAMinute(ctx, func() api.Answer { return server.signInAs(ctx, who) })
			})

			providers.hideKeys()

			return errors.Join(hidden, shown, server.onEachProvider(func(who, _ identity) error {
				return server.signInAs(ctx, who).Is(http.StatusCreated)
			}))
		})(ctx, own)
	})
}

func (p trustedProviders) hideKeys() {
	p.Google.HideKeys()
	p.Apple.HideKeys()
}

func (p trustedProviders) showKeysAgain() {
	p.Google.ShowKeysAgain()
	p.Apple.ShowKeysAgain()
}

func hasNoKeys(answer api.Answer) error {
	return answer.RefusesWith(http.StatusServiceUnavailable, "service_unavailable")
}

// readsKeysRarelyOf sends the tokens one after the other, then all together.
func (s serverWithProviders) readsKeysRarelyOf(ctx context.Context, who identity) error {
	const count = 10

	if err := s.signInAs(ctx, who).Is(http.StatusCreated); err != nil {
		return err
	}

	before := who.provider.KeyReads()
	unknown := func() api.Answer { return s.sendTokenOfUnknownKey(ctx, who) }

	var failures []error

	for range count {
		failures = append(failures, isWrongToken(unknown()))
	}

	_, err := countOf(atOnce(count, unknown), http.StatusUnauthorized, http.StatusServiceUnavailable)
	failures = append(failures, err)

	if reads := who.provider.KeyReads() - before; reads > readsPerMinute {
		failures = append(failures,
			fmt.Errorf("%d tokens with an unknown key made the core read the keys %d times", 2*count, reads))
	}

	return errors.Join(append(failures, s.signInAs(ctx, who).Is(http.StatusCreated))...)
}

func (s serverWithProviders) sendTokenOfUnknownKey(ctx context.Context, who identity) api.Answer {
	return s.signInWithChanged(ctx, who, func(token *openid.IDToken) { token.Header["kid"] = "unknown-" + rand.Text() })
}

// signInWithChanged changes the token before the provider signs it.
func (s serverWithProviders) signInWithChanged(
	ctx context.Context, who identity, change func(*openid.IDToken),
) api.Answer {
	given, err := s.askForNonce(ctx)
	if err != nil {
		return api.Failed(err)
	}

	token := who.tokenWith(given.Nonce)
	change(token)

	signed, err := token.Sign()
	if err != nil {
		return api.Failed(err)
	}

	return s.sendToken(ctx, signed)
}
