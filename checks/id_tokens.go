package checks

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/openid"
)

// tokenRefusals checks what an ID token says, and who signed it.
func (s *sharedProviders) tokenRefusals() []Check {
	return []Check{
		{Says: "opens a session with a right token of Google or Apple, for each application of the project",
			Rules: []string{"J49", "J21"}, Step: 11, Run: s.onServer(takesRightTokens)},
		{Says: "refuses a token of another issuer, application, date, nonce or signature",
			Rules: []string{"J49"}, Step: 11, Run: s.onServer(refusesWrongTokens)},
		{Says: "links no account with a wrong token",
			Rules: []string{"J49"}, Step: 11, Run: s.onServer(linksNoWrongToken)},
	}
}

func takesRightTokens(ctx context.Context, server serverWithProviders) error {
	phone := server.onGoogle("on-the-phone")
	phone.application = googlePhoneApplication
	iPhone := server.onApple("on-the-iphone")
	iPhone.application = applePhoneApplication

	return checkEach(map[string]identity{
		"google": server.onGoogle("ada"), "apple": server.onApple("ada"),
		"google, on another application": phone, "apple, on another application": iPhone,
	}, func(who identity) error {
		opened, err := server.openSessionAs(ctx, who)
		if err != nil {
			return err
		}

		method := "google"
		if who.provider == server.apple {
			method = "apple"
		}

		return errors.Join(opened.hasSessions(ctx, 1), opened.isSignedInBy(ctx, method))
	})
}

// wrongTokens changes one thing each time, before the provider signs.
func wrongTokens() map[string]func(*openid.IDToken) {
	return map[string]func(*openid.IDToken){
		"another issuer":      func(one *openid.IDToken) { one.Claims["iss"] = "https://accounts.example.com" },
		"no issuer":           func(one *openid.IDToken) { delete(one.Claims, "iss") },
		"another application": func(one *openid.IDToken) { one.Claims["aud"] = "456-web.apps.googleusercontent.com" },
		"no application":      func(one *openid.IDToken) { delete(one.Claims, "aud") },
		"an expired token":    func(one *openid.IDToken) { one.Claims["exp"] = time.Now().Add(-10 * time.Minute).Unix() },
		"no expiry":           func(one *openid.IDToken) { delete(one.Claims, "exp") },
		"another nonce":       func(one *openid.IDToken) { one.Claims["nonce"] = strings.Repeat("a", 64) },
		"no nonce":            func(one *openid.IDToken) { delete(one.Claims, "nonce") },
		"no subject":          func(one *openid.IDToken) { delete(one.Claims, "sub") },
		"an unknown key":      func(one *openid.IDToken) { one.Header["kid"] = "a-key-that-nobody-published" },
	}
}

// eachWrongToken gives each refused token by what is wrong. The other identity is at the other provider.
func (s serverWithProviders) eachWrongToken(ctx context.Context, who, other identity) (map[string]string, error) {
	signings := map[string]func(*openid.IDToken) (string, error){
		"nothing signs it":                  (*openid.IDToken).WithoutSignature,
		"another algorithm":                 (*openid.IDToken).SignWithAnotherAlgorithm,
		"the public key as a secret":        (*openid.IDToken).SignWithPublicKey,
		"somebody else after the signature": changedAfterItsSignature,
	}

	changes := wrongTokens()
	changes["the application of the other provider"] = func(one *openid.IDToken) { one.Claims["aud"] = other.application }
	changes["the key of the other provider"] = func(one *openid.IDToken) { one.UseKeyOf(other.tokenWith("")) }
	changes["the name of the other provider"] = func(one *openid.IDToken) {
		one.Claims["iss"], one.Claims["aud"] = other.tokenWith("").Claims["iss"], other.application
	}

	for name, change := range changes {
		signings[name] = func(one *openid.IDToken) (string, error) {
			change(one)

			return one.Sign()
		}
	}

	return s.writeTokens(ctx, who, signings)
}

func (s serverWithProviders) writeTokens(
	ctx context.Context, who identity, signings map[string]func(*openid.IDToken) (string, error),
) (map[string]string, error) {
	var failures []error

	written := map[string]string{"a text that is not a token": "not-a-token"}

	for name, sign := range signings {
		given, err := s.askForNonce(ctx)
		token, signErr := sign(who.tokenWith(given.Nonce))
		written[name] = token
		failures = append(failures, err, signErr)
	}

	return written, errors.Join(failures...)
}

func changedAfterItsSignature(token *openid.IDToken) (string, error) {
	signed, err := token.Sign()
	token.Claims["sub"] = "somebody-else"
	changed, changeErr := token.Sign()

	return changed[:strings.LastIndex(changed, ".")] + signed[strings.LastIndex(signed, "."):], errors.Join(err, changeErr)
}

func (s serverWithProviders) onEachProvider(run func(who, other identity) error) error {
	google, apple := s.onGoogle("ada"), s.onApple("ada")

	return errors.Join(run(google, apple), run(apple, google))
}

// refusesWrongTokens signs in too: the refusals of a core that reads no key would say nothing.
func refusesWrongTokens(ctx context.Context, server serverWithProviders) error {
	return server.onEachProvider(func(who, other identity) error {
		if err := server.signInAs(ctx, who).Is(http.StatusCreated); err != nil {
			return err
		}

		return errors.Join(server.refusesEachWrongToken(ctx, who, other, func(token string) api.Answer {
			return server.sendToken(ctx, token)
		}), server.signInAs(ctx, who).Is(http.StatusCreated))
	})
}

func (s serverWithProviders) refusesEachWrongToken(
	ctx context.Context, who, other identity, send func(token string) api.Answer,
) error {
	tokens, err := s.eachWrongToken(ctx, who, other)
	if err != nil {
		return err
	}

	return checkEach(tokens, func(token string) error { return isWrongToken(send(token)) })
}

// linksNoWrongToken links the right accounts after the wrong ones.
func linksNoWrongToken(ctx context.Context, server serverWithProviders) error {
	member, err := server.member().openSession(ctx)
	if err != nil {
		return err
	}

	return errors.Join(server.onEachProvider(func(who, other identity) error {
		return errors.Join(server.refusesEachWrongToken(ctx, who, other, func(token string) api.Answer {
			return member.sendLink(ctx, token)
		}), server.link(ctx, member, who).Is(http.StatusCreated))
	}), member.hasLinks(ctx, "apple", "google"))
}
