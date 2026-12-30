package checks

import (
	"context"
	"errors"
	"maps"
	"net/http"

	"github.com/orbelhq/conformance/program"
	"github.com/orbelhq/conformance/webauthn"
)

// passkeyStarts checks the settings of the passkeys.
func passkeyStarts() []Check {
	return []Check{
		{Says: "refuses to start with passkeys and without their domain, or with an address in its place",
			Rules: []string{"J46", "P2"}, Step: 11, Run: onPasskeyWitness(refusesWrongPasskeyDomains)},
		{Says: "keeps the passkeys of localhost without any setting, on the machine of a developer",
			Rules: []string{"J46"}, Step: 11, Run: onPasskeyWitness(onSQLiteProject(takesPasskeysOfLocalhost))},
		{Says: "takes a passkey that the devices of the same person share",
			Rules: []string{"J46"}, Step: 11, Run: onPasskeyServer(takesASharedPasskey)},
		{Says: "takes a passkey from the websites and the app that the project declared, in the domain of its passkeys",
			Rules: []string{"J46"}, Step: 11, Run: onPasskeyServer(takesPasskeysOfDeclaredPlaces)},
	}
}

func refusesWrongPasskeyDomains(ctx context.Context, witness Witness) error {
	return checkEach(map[string]string{
		"absent": "", "an address": "https://" + domainOfPasskeys,
	}, func(domain string) error {
		settings := emailSettings("smtps", "127.0.0.1:9")
		maps.Copy(settings, authSettings())

		if domain != "" {
			settings[passkeyDomainSetting] = domain
		}

		return startRefusal{settings, []string{passkeyDomainSetting}}.check(ctx, witness)
	})
}

func takesPasskeysOfLocalhost(ctx context.Context, own project) error {
	return withAuthServer(program.Settings{"ENVIRONMENT": "local"}, func(ctx context.Context, server authServer) error {
		_, passkey, err := server.addPasskey(ctx)
		if err != nil {
			return err
		}

		return errors.Join(
			server.signInWithPasskey(ctx, passkey).Is(http.StatusCreated),
			isWrongPasskey(server.signInChanged(ctx, passkey, func(one *webauthn.Ceremony) {
				one.Domain, one.Origin = domainOfPasskeys, "https://"+domainOfPasskeys
			})),
		)
	})(ctx, own)
}

func takesASharedPasskey(ctx context.Context, server authServer) error {
	member, err := server.member().openSession(ctx)
	if err != nil {
		return err
	}

	shared := func(ceremony *webauthn.Ceremony) { ceremony.Flags |= webauthn.IsShared }

	passkey, answer := member.addChangedPasskey(ctx, shared)
	if err = answer.Is(http.StatusCreated); err != nil {
		return err
	}

	return server.signInChanged(ctx, passkey, shared).Is(http.StatusCreated)
}

func takesPasskeysOfDeclaredPlaces(ctx context.Context, server authServer) error {
	member, err := server.member().openSession(ctx)
	if err != nil {
		return err
	}

	return checkEach(map[string]string{
		"the domain": "https://" + domainOfPasskeys, "a website": siteInTheDomain, "the Android app": androidApp,
	}, func(origin string) error {
		from := func(ceremony *webauthn.Ceremony) { ceremony.Origin = origin }

		passkey, answer := member.addChangedPasskey(ctx, from)
		if err := answer.Is(http.StatusCreated); err != nil {
			return err
		}

		return server.signInChanged(ctx, passkey, from).Is(http.StatusCreated)
	})
}
