package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/webauthn"
)

// passkeyRefusals checks what a passkey signs, when it is added and when it signs in.
func passkeyRefusals() []Check {
	return []Check{
		{Says: "refuses a sign in signed for another domain or website, in a frame, or without the person, all in one way",
			Rules: []string{"J46"}, Step: 11, Run: onPasskeyServer(refusesWrongPasskeySignIns)},
		{Says: "refuses a new passkey made for another domain or website, in a frame, or without the person, all in one way",
			Rules: []string{"J46"}, Step: 11, Run: onPasskeyServer(refusesWrongNewPasskeys)},
	}
}

// wrongCeremonies changes one thing each time. A real browser, or a real device, would not sign.
func wrongCeremonies() map[string]func(*webauthn.Ceremony) {
	changes := map[string]func(*webauthn.Ceremony){
		"another domain": func(one *webauthn.Ceremony) { one.Domain = "example.org" },
		"a subdomain":    func(one *webauthn.Ceremony) { one.Domain = "team." + domainOfPasskeys },
		"a frame of another website": func(one *webauthn.Ceremony) {
			one.IsInFrame, one.TopOrigin = true, siteOutsideTheDomain
		},
		"a frame without its website": func(one *webauthn.Ceremony) { one.IsInFrame = true },
		"nobody there":                func(one *webauthn.Ceremony) { one.Flags = webauthn.PersonIsVerified },
		"nobody verified":             func(one *webauthn.Ceremony) { one.Flags = webauthn.PersonIsPresent },
		"another request":             func(one *webauthn.Ceremony) { one.Challenge = strings.Repeat("A", 43) },
		"another type":                func(one *webauthn.Ceremony) { one.Type = "payment.get" },
	}

	for name, origin := range map[string]string{
		"a declared website outside the domain": siteOutsideTheDomain,
		"a website that is not declared":        "https://other." + domainOfPasskeys,
		"a declared website with an alike name": siteWithAnAlikeName,
		"a website without encryption":          "http://" + domainOfPasskeys,
		"another port":                          "https://" + domainOfPasskeys + ":8443",
		"another Android app":                   "android:apk-key-hash:" + strings.Repeat("A", 43),
	} {
		changes[name] = func(one *webauthn.Ceremony) { one.Origin = origin }
	}

	return changes
}

func refusesWrongPasskeySignIns(ctx context.Context, server authServer) error {
	_, passkey, err := server.addPasskey(ctx)
	if err != nil {
		return err
	}

	return errors.Join(
		refusesEachPasskeyAlike(func(change func(*webauthn.Ceremony)) api.Answer {
			return server.signInChanged(ctx, passkey, change)
		}),
		server.signInWithPasskey(ctx, passkey).Is(http.StatusCreated),
	)
}

func refusesWrongNewPasskeys(ctx context.Context, server authServer) error {
	member, err := server.member().openSession(ctx)
	if err != nil {
		return err
	}

	err = refusesEachPasskeyAlike(func(change func(*webauthn.Ceremony)) api.Answer {
		_, answer := member.addChangedPasskey(ctx, change)

		return answer
	})
	_, honestErr := member.addPasskey(ctx)

	return errors.Join(err, honestErr)
}

// refusesEachPasskeyAlike sends each wrong ceremony. The refusals do not say what is wrong.
func refusesEachPasskeyAlike(send func(change func(*webauthn.Ceremony)) api.Answer) error {
	bodies := map[string]bool{}

	err := checkEach(wrongCeremonies(), func(change func(*webauthn.Ceremony)) error {
		answer := send(change)
		bodies[answer.Body] = true

		return isWrongPasskey(answer)
	})
	if err == nil && len(bodies) != 1 {
		err = fmt.Errorf("the refusals of a passkey have %d different bodies", len(bodies))
	}

	return err
}

func (s authServer) signInOutsideTheDomain(ctx context.Context, passkey *webauthn.Passkey) api.Answer {
	return s.signInChanged(ctx, passkey, func(one *webauthn.Ceremony) { one.Origin = siteOutsideTheDomain })
}

// opensNoSessionOfAnotherUser sends the passkey of the member with the handle of the teammate, which nothing signs.
// A core can refuse it, or see the member.
func opensNoSessionOfAnotherUser(ctx context.Context, server authServer) error {
	_, passkey, err := server.addPasskey(ctx)
	teammate, teammateErr := server.addTeammate(ctx)

	if err = errors.Join(err, teammateErr); err != nil {
		return err
	}

	ofTeammate, err := teammate.addPasskey(ctx)
	if err != nil {
		return err
	}

	changed := *passkey
	changed.UserHandle = ofTeammate.UserHandle

	if answer := server.signInWithPasskey(ctx, &changed); answer.Is(http.StatusCreated) != nil {
		err = isWrongPasskey(answer)
	}

	return errors.Join(err, teammate.hasSessions(ctx, 1), server.signInWithPasskey(ctx, passkey).Is(http.StatusCreated))
}

func refusesUnknownPasskeys(ctx context.Context, server authServer) error {
	member, passkey, err := server.addPasskey(ctx)
	if err != nil {
		return err
	}

	forged, err := passkey.Forge()
	unknown, answer := member.addChangedPasskey(ctx, func(one *webauthn.Ceremony) { one.Domain = "example.org" })

	if err = errors.Join(err, isWrongPasskey(answer)); err != nil {
		return err
	}

	return errors.Join(
		refusesPasskeysAlike(server.signInWithPasskey(ctx, unknown), server.signInWithPasskey(ctx, forged)),
		server.signInWithPasskey(ctx, passkey).Is(http.StatusCreated),
	)
}

func refusesPasskeysAlike(first, second api.Answer) error {
	err := errors.Join(isWrongPasskey(first), isWrongPasskey(second))
	if err == nil && first.Body != second.Body {
		err = first.Wrong("another passkey is refused in another way: %s", second.Body)
	}

	return err
}

func (u user) addChangedPasskey(
	ctx context.Context, change func(*webauthn.Ceremony),
) (*webauthn.Passkey, api.Answer) {
	request, ceremony, err := u.prepareNewPasskey(ctx)
	if err != nil {
		return nil, api.Failed(err)
	}

	change(&ceremony)

	passkey, err := webauthn.New()
	if err != nil {
		return nil, api.Failed(err)
	}

	return passkey, u.answerWith(ctx, passkey, request, ceremony)
}

func (s authServer) signInChanged(
	ctx context.Context, passkey *webauthn.Passkey, change func(*webauthn.Ceremony),
) api.Answer {
	request, err := s.requestPasskeySignIn(ctx)
	if err != nil {
		return api.Failed(err)
	}

	ceremony := request.read.SignIn()
	change(&ceremony)

	credential, err := passkey.Sign(ceremony)
	if err != nil {
		return api.Failed(err)
	}

	return s.sendSignature(ctx, request, credential)
}
