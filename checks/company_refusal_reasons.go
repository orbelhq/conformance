package checks

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

const (
	refusalReason  = "event.reason"
	invalidToken   = "invalid_token"
	expiredToken   = "token_expired"
	wrongIssuer    = "wrong_issuer"
	wrongAudience  = "wrong_audience"
	unknownSigning = "unknown_signing_key"
)

func companyRefusalReasons() []Check {
	return []Check{
		{Says: "says in its logs alone why it refuses the token of a company, and nothing without a refused token",
			Rules: []string{"J67", "O4"}, Step: 14, Run: onCompanyServer(saysWhyInTheLogs)},
	}
}

// saysWhyInTheLogs asks for an exact word only when a single thing is wrong, and the rules name it.
func saysWhyInTheLogs(ctx context.Context, server companyServer) error {
	expected := map[string]string{
		"an expired token": expiredToken, "another issuer": wrongIssuer, "another application": wrongAudience,
		"an unknown key": unknownSigning, "a text that is not a token": invalidToken,
		"somebody else after the signature": invalidToken, "the core itself": invalidToken,
	}

	tokens, err := server.wrongCompanyTokens()
	failures := []error{err}

	for name, token := range tokens {
		reason, err := server.reasonOf(ctx, server.askWith(ctx, token))
		if err == nil {
			err = hasReason(reason, expected[name])
		}

		if err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", name, err))
		}
	}

	return errors.Join(append(failures, server.saysNoReasonWithoutARefusedToken(ctx))...)
}

// hasReason accepts any word of the rules when none is expected.
func hasReason(reason, expected string) error {
	accepted := []string{expiredToken, wrongIssuer, wrongAudience, unknownSigning, invalidToken}
	if expected != "" {
		accepted = []string{expected}
	}

	if !slices.Contains(accepted, reason) {
		return fmt.Errorf("%s is %q, expected one of %q", refusalReason, reason, accepted)
	}

	return nil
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

// reasonOf reads the line that ends the request. The text is empty when this line gives no reason.
func (s companyServer) reasonOf(ctx context.Context, answer api.Answer) (string, error) {
	lines, err := s.process.Output.WaitForRequestLines(ctx, answer.RequestID)
	if err != nil {
		return "", err
	}

	at := slices.IndexFunc(lines, func(line program.Line) bool { return line["event.name"] == "http.request" })

	reason, isThere := lines[at][refusalReason]
	if !isThere {
		return "", nil
	}

	text, isText := reason.(string)
	if !isText || text == "" {
		return "", fmt.Errorf("%s is %v, expected a word", refusalReason, reason)
	}

	return text, nil
}
