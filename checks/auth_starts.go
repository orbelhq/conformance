package checks

import (
	"context"
	"errors"
	"net/http"
	"strings"
)

func authStarts() []Check {
	return []Check{
		{Says: "refuses to start without a right AUTH_KEY",
			Rules: []string{"J22", "J44"}, Step: 11, Run: onAuthWitness(refusesWrongAuthKeys)},
		{Says: "refuses to start when OTPS_PER_IP is not a number",
			Rules: []string{"J27", "P2"}, Step: 11, Run: onAuthWitness(refusesAWrongLimitOfCodes)},
		{Says: "refuses to start when a way to sign in is written twice",
			Rules: []string{"J22"}, Step: 11, Run: refusesAuthProject("method-written-twice")},
		{Says: "refuses to start without a class that follows UserProvider, or with two",
			Rules: []string{"J64"}, Step: 11, Run: refusesWithoutOneUserProvider},
		{Says: "refuses to start when a code creates accounts, and no class follows UserCreator",
			Rules: []string{"J64"}, Step: 11, Run: refusesAuthProject("no-user-creator", "UserCreator")},
		{Says: "has no address and no field for the ways to sign in that the project does not use",
			Rules: []string{"J20"}, Step: 11, Run: onAuthServer(nil, hasOnlyTheWaysOfTheProject)},
		{Says: "refuses an email and a phone together, or neither, when the project accepts both, and sends nothing",
			Rules: []string{"J20"}, Step: 11, Run: onSMSServer(asksForOneContact)},
	}
}

func refusesWrongAuthKeys(ctx context.Context, witness Witness) error {
	short := strings.Repeat("k", 31)

	return checkEach(map[string]string{
		"absent": "", "too short": short, "the secret of another setting": misplacedValue,
		"nothing after the comma": authKey + ",", "nothing before it": "," + authKey,
		"too short after the comma": authKey + "," + short, "too short before it": short + "," + authKey,
	}, func(key string) error {
		settings := emailSettings(smtpsScheme, "127.0.0.1:9")
		if key != "" {
			settings["AUTH_KEY"] = key
		}

		return startRefusal{settings, []string{"AUTH_KEY"}}.check(ctx, witness)
	})
}

func refusesAWrongLimitOfCodes(ctx context.Context, witness Witness) error {
	settings := emailSettings(smtpsScheme, "127.0.0.1:9")
	settings["AUTH_KEY"] = authKey
	settings["OTPS_PER_IP"] = misplacedValue

	return startRefusal{settings, []string{"OTPS_PER_IP"}}.check(ctx, witness)
}

// refusesAuthProject starts a project of the folder `auth/faults`. Its settings are right.
func refusesAuthProject(name string, says ...string) func(context.Context, Witness) error {
	return onAuthWitness(func(ctx context.Context, witness Witness) error {
		settings := emailSettings(smtpsScheme, "127.0.0.1:9")
		settings["AUTH_KEY"] = authKey

		return startRefusal{settings, says}.check(ctx, faultyWitness(witness, name))
	})
}

func refusesWithoutOneUserProvider(ctx context.Context, witness Witness) error {
	return checkEach(map[string]string{
		"no class": "no-user-provider", "two classes": "two-user-providers",
	}, func(name string) error {
		return refusesAuthProject(name, "UserProvider")(ctx, witness)
	})
}

func hasOnlyTheWaysOfTheProject(ctx context.Context, server authServer) error {
	addresses := map[string]string{}
	for _, name := range []string{
		"pins", "pin-sessions", "authenticators", "mfa-sessions", "passkey-registrations", "passkeys",
		"passkey-challenges", "passkey-sessions",
		"phone/change", "phone/confirm", "id-token-nonces", "id-token-sessions", "account-links",
	} {
		addresses[name] = "/v1/" + name
	}

	if err := checkEach(addresses, func(path string) error {
		return server.client.Post(ctx, path, "{}").RefusesWith(http.StatusNotFound, "route_not_found")
	}); err != nil {
		return err
	}

	body := objectOf(field("email", memberEmail), field("phone", "+33612345678"))

	return errors.Join(
		server.client.Post(ctx, otps, body).Blames("phone: unknown_field"),
		server.client.Post(ctx, otps, "{}").Blames("email: required"),
	)
}
