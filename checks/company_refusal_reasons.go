package checks

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/orbelhq/conformance/api"
)

const (
	refusalReason     = "event.reason"
	invalidToken      = "invalid_token"
	tokenExpired      = "token_expired"
	wrongIssuer       = "wrong_issuer"
	wrongAudience     = "wrong_audience"
	unknownSigningKey = "unknown_signing_key"
)

func companyRefusalReasons() []Check {
	return []Check{
		{Says: "says why it refuses the token of a company in the line of the request, and nothing without a refused token",
			Rules: []string{"J67"}, Step: 14, Run: onCompanyServer(saysWhyInTheLogs)},
	}
}

// reasonsOfWrongTokens gives two words where a token is wrong in two ways, or where the rules do not choose.
func reasonsOfWrongTokens() map[string][]string {
	return map[string][]string{
		"an expired token":                  {tokenExpired},
		"no expiry":                         {tokenExpired, invalidToken},
		"another issuer":                    {wrongIssuer},
		"no issuer":                         {wrongIssuer, invalidToken},
		"another company":                   {wrongIssuer, unknownSigningKey},
		"another application":               {wrongAudience},
		"no application":                    {wrongAudience, invalidToken},
		"an unknown key":                    {unknownSigningKey},
		"the key of another company":        {unknownSigningKey, invalidToken},
		"another algorithm":                 {unknownSigningKey, invalidToken},
		"the public key as a secret":        {unknownSigningKey, invalidToken},
		"nothing signs it":                  {unknownSigningKey, invalidToken},
		"somebody else after the signature": {invalidToken},
		"no user":                           {invalidToken},
		"an empty user":                     {invalidToken},
		"the core itself":                   {invalidToken},
		"a text that is not a token":        {invalidToken},
	}
}

func saysWhyInTheLogs(ctx context.Context, server companyServer) error {
	tokens, err := server.wrongCompanyTokens()
	failures := []error{err}
	accepted := reasonsOfWrongTokens()

	for name, token := range tokens {
		reason, err := server.reasonOf(ctx, server.askWith(ctx, token))
		if err == nil && !slices.Contains(accepted[name], reason) {
			err = fmt.Errorf("%s is %q, expected one of %q", refusalReason, reason, accepted[name])
		}

		if err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", name, err))
		}
	}

	return errors.Join(append(failures, server.saysNoReasonWithoutARefusedToken(ctx))...)
}

func (s companyServer) saysNoReasonWithoutARefusedToken(ctx context.Context) error {
	return checkEach(map[string]api.Answer{
		"no token": s.client.Get(ctx, senderAddress), "a right token": s.askAs(ctx, "ada"),
	}, func(answer api.Answer) error {
		reason, err := s.reasonOf(ctx, answer)
		if err == nil && reason != "" {
			err = fmt.Errorf("%s is %q, expected nothing", refusalReason, reason)
		}

		return err
	})
}

// reasonOf refuses a reason on any other line than the one that ends the request. It is empty when there is none.
func (s companyServer) reasonOf(ctx context.Context, answer api.Answer) (string, error) {
	if err := answer.Failure(); err != nil {
		return "", err
	}

	lines, err := s.process.Output.WaitForRequestLines(ctx, answer.RequestID)
	if err != nil {
		return "", err
	}

	found := ""

	for _, line := range lines {
		reason, isThere := line[refusalReason]
		if !isThere {
			continue
		}

		text, isText := reason.(string)
		if !isText || text == "" || line["event.name"] != "http.request" {
			return "", fmt.Errorf("%s is %v in the line %v", refusalReason, reason, line["event.name"])
		}

		found = text
	}

	return found, nil
}
