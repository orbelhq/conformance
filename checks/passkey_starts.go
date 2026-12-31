package checks

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/orbelhq/conformance/program"
	"github.com/orbelhq/conformance/webauthn"
)

// passkeyStarts checks the settings of the passkeys, and the devices that they come from.
func passkeyStarts() []Check {
	return []Check{
		{Says: "refuses to start with passkeys and without their domain, or with an address in its place",
			Rules: []string{"J46", "P2"}, Step: 11, Run: onPasskeyWitness(refusesWrongPasskeyDomains)},
		{Says: "refuses to start when nobody can sign in a first time to add a passkey, and a PIN does not suffice",
			Rules: []string{"J48", "J22"}, Step: 11, Run: onAuthWitness(refusesPasskeysWithoutAnotherSignIn)},
		{Says: "starts with passkeys as the only line when the project has its own sign in, which opens the way to add one",
			Rules: []string{"J48"}, Step: 11, Run: onWitnessIn("auth/passkeys-as-only-line",
				onSQLiteProject(withAuthServer(passkeySettings(), signsInWithAPasskey)))},
		{Says: "keeps the passkeys of localhost without any setting, on the machine of a developer",
			Rules: []string{"J46"}, Step: 11, Run: onPasskeyWitness(onSQLiteProject(takesPasskeysOfLocalhost))},
		{Says: "takes a passkey that the devices of the same person share",
			Rules: []string{"J46"}, Step: 11, Run: onPasskeyServer(takesASharedPasskey)},
		{Says: "refuses a passkey whose counter goes back, as a copy of it would do",
			Rules: []string{"J46"}, Step: 11, Run: onPasskeyServer(refusesACounterThatGoesBack)},
		{Says: "takes a passkey from the websites and the app that the project declared, in the domain of its passkeys",
			Rules: []string{"J46"}, Step: 11, Run: onPasskeyServer(takesPasskeysOfDeclaredPlaces)},
	}
}

func refusesWrongPasskeyDomains(ctx context.Context, witness Witness) error {
	return checkEach(map[string]string{
		"absent": "", "an address": "https://" + domainOfPasskeys,
	}, func(domain string) error {
		settings := emailSettings(smtpsScheme, "127.0.0.1:9")
		maps.Copy(settings, authSettings())

		if domain != "" {
			settings[passkeyDomainSetting] = domain
		}

		return startRefusal{settings, []string{passkeyDomainSetting}}.check(ctx, witness)
	})
}

// refusesPasskeysWithoutAnotherSignIn accepts a refusal that speaks of the PIN, which needs another sign in too.
func refusesPasskeysWithoutAnotherSignIn(ctx context.Context, witness Witness) error {
	return errors.Join(
		refusesPasskeyProject(ctx, witness, "passkey-alone", "passkey"),
		refusesPasskeyProject(ctx, witness, "passkey-and-pin", "passkey", "pin"),
	)
}

// refusesPasskeyProject starts a project of the folder `auth/faults`. A sentence of its refusal holds one of the words.
func refusesPasskeyProject(ctx context.Context, witness Witness, name string, words ...string) error {
	settings := emailSettings(smtpsScheme, "127.0.0.1:9")
	maps.Copy(settings, authSettings())
	maps.Copy(settings, passkeySettings())

	output, err := startRefusal{settings: settings}.output(ctx, faultyWitness(witness, name))
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}

	// The path of the folder holds these words too.
	output = strings.ReplaceAll(output, name, "")
	if !slices.ContainsFunc(words, func(word string) bool { return holdsSentenceWith(output, word) == nil }) {
		return fmt.Errorf("%s: no sentence holds one of the words %q: %.800s", name, words, output)
	}

	return nil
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
