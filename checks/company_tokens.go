package checks

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/openid"
)

// companyTokens checks what a token of the company says, and who signed it.
func companyTokens() []Check {
	return []Check{
		{Says: "takes the token of a company on each route that is not public, and gives its user to the action",
			Rules: []string{"J66", "J22"}, Step: 14, Run: onCompanyServer(takesTokensOfTheCompany)},
		{Says: "refuses a token of another company, application, date, user or signature, and never says why",
			Rules: []string{"J67", "J65"}, Step: 14, Run: onCompanyServer(refusesWrongCompanyTokens)},
		{Says: "takes a token for several applications when it names this one, and refuses it when it does not",
			Rules: []string{"J67", "J65"}, Step: 14, Run: onCompanyServer(looksForItselfInTheApplications)},
		{Says: "takes a token whatever its groups and its roles hold",
			Rules: []string{"J71"}, Step: 14, Run: onCompanyServer(ignoresGroupsAndRoles)},
		{Says: "follows the algorithm of the published key, never the one of the token",
			Rules: []string{"J67"}, Step: 14, Run: onCompanyServer(followsTheAlgorithmOfTheKey)},
		{Says: "takes no shared secret for a key, even when the company publishes it",
			Rules: []string{"J67"}, Step: 14, Run: onCompanyServer(takesNoSharedSecret)},
		{Says: "calls no company on a private address that nobody allowed",
			Rules: []string{"J69", "P16"}, Step: 14, Run: onCompanyServerWith(allowNoPrivateHost, callsNoPrivateCompany)},
		{Says: "believes no company whose certificate comes from an unknown authority",
			Rules: []string{"J69"}, Step: 14, Run: onCompanyServerWith(trustNoAuthority, believesNoUnknownCompany)},
	}
}

func takesTokensOfTheCompany(ctx context.Context, server companyServer) error {
	const machine = "5f0c2a4e-7d5b-4f0a-9d0e-3b1f6a1c2d3e"

	return errors.Join(
		isUnauthenticated(server.client.Get(ctx, senderAddress)), server.client.Get(ctx, visitorAddress).Is(http.StatusOK),
		isUnauthenticated(server.client.Get(ctx, teamSenderAddress)),
		server.knows(ctx, "ada"), server.knows(ctx, machine),
		isAnsweredTo(teamMember, server.askAt(ctx, teamSenderAddress, teamMember)),
		isForbidden(server.askAt(ctx, teamSenderAddress, "ada")),
	)
}

// wrongCompanyTokens gives each refused token by what is wrong.
func (s companyServer) wrongCompanyTokens() (map[string]string, error) {
	other, err := openid.StartCompany()
	defer other.Leave()

	if err != nil {
		return nil, err
	}

	signings := map[string]func(*openid.Token) (string, error){
		"nothing signs it":                  (*openid.Token).WithoutSignature,
		"another algorithm":                 (*openid.Token).SignWithRS512,
		"the public key as a secret":        (*openid.Token).SignWithPublicKey,
		"somebody else after the signature": changedAfterItsSignature,
		"the key of another company": func(one *openid.Token) (string, error) {
			one.UseKeyOf(other.NewAccessToken("ada", depotAudience))

			return one.Sign()
		},
		"another company": func(*openid.Token) (string, error) {
			return other.NewAccessToken("ada", depotAudience).Sign()
		},
	}

	for name, change := range wrongCompanyClaims() {
		signings[name] = func(one *openid.Token) (string, error) {
			change(one)

			return one.Sign()
		}
	}

	return s.signEach(signings)
}

// wrongCompanyClaims changes one thing each time, before the company signs.
func wrongCompanyClaims() map[string]func(*openid.Token) {
	return map[string]func(*openid.Token){
		"another issuer":      func(one *openid.Token) { one.Claims["iss"] = "https://login.partner.example" },
		"no issuer":           func(one *openid.Token) { delete(one.Claims, "iss") },
		"another application": func(one *openid.Token) { one.Claims["aud"] = "shop" },
		"no application":      func(one *openid.Token) { delete(one.Claims, "aud") },
		"an expired token":    func(one *openid.Token) { one.Claims["exp"] = time.Now().Add(-10 * time.Minute).Unix() },
		"no expiry":           func(one *openid.Token) { delete(one.Claims, "exp") },
		"no user":             func(one *openid.Token) { delete(one.Claims, "sub") },
		"an empty user":       func(one *openid.Token) { one.Claims["sub"] = "" },
		"the core itself":     func(one *openid.Token) { one.Claims["sub"] = "system" },
		"an unknown key":      func(one *openid.Token) { one.Header["kid"] = "a-key-that-nobody-published" },
	}
}

func (s companyServer) signEach(signings map[string]func(*openid.Token) (string, error)) (map[string]string, error) {
	var failures []error

	written := map[string]string{"a text that is not a token": "not-a-token"}

	for name, sign := range signings {
		token, err := sign(s.company.NewAccessToken("ada", depotAudience))
		written[name] = token
		failures = append(failures, err)
	}

	return written, errors.Join(failures...)
}

// refusesWrongCompanyTokens signs in too: the refusals of a core that reads no key would say nothing.
func refusesWrongCompanyTokens(ctx context.Context, server companyServer) error {
	tokens, err := server.wrongCompanyTokens()
	if err = errors.Join(err, server.knows(ctx, "ada")); err != nil {
		return err
	}

	wrong := map[string]api.Request{}
	for name, token := range tokens {
		wrong[name] = requestWithToken(senderAddress, token)
	}

	return errors.Join(refusesWithoutSayingWhy(ctx, server.client, wrong), server.knows(ctx, "ada"))
}

func looksForItselfInTheApplications(ctx context.Context, server companyServer) error {
	askFor := func(applications ...string) api.Answer {
		return server.askChanged(ctx, func(one *openid.Token) { one.Claims["aud"] = applications })
	}

	return errors.Join(isAnsweredTo("ada", askFor("shop", depotAudience)), isUnauthenticated(askFor("shop", "factory")))
}

func ignoresGroupsAndRoles(ctx context.Context, server companyServer) error {
	return checkEach(map[string]any{
		"a list": []string{"admin", "staff"}, "a text": "admin", "a number": 7,
		"an object": map[string]any{"roles": []string{"admin"}},
	}, func(given any) error {
		return isAnsweredTo("ada", server.askChanged(ctx, func(one *openid.Token) {
			for _, name := range []string{"groups", "roles", "realm_access"} {
				one.Claims[name] = given
			}
		}))
	})
}
