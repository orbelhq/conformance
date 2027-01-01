package checks

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/mcp"
	"github.com/orbelhq/conformance/program"
)

const (
	publicAddressSetting = "PUBLIC_URL"
	publicAddress        = "https://api.example.com"
)

// companyTools checks a project with both packages, `mcp` and `jwt`.
func companyTools() []Check {
	return []Check{
		{Says: "refuses to start without a right public address when an AI signs in with the service of a company",
			Rules: []string{"U7", "P2"}, Step: 15, Run: onMCPWitness(onWitnessIn("company", refusesNoPublicAddress))},
		{Says: "tells an AI where the user of a company signs in, then accepts the token of this company",
			Rules: []string{"U7", "J66"}, Step: 15, Run: onMCPWitness(onWitnessIn("company", onSQLiteProject(
				withCompany(givePublicAddress, tellsWhereToSignIn))))},
	}
}

func refusesNoPublicAddress(ctx context.Context, witness Witness) error {
	withoutScheme := program.Settings{publicAddressSetting: "api.example.com"}

	return errors.Join(
		startRefusal{startWithoutCompany(nil), []string{publicAddressSetting}}.check(ctx, witness),
		startRefusal{startWithoutCompany(withoutScheme), []string{publicAddressSetting}}.check(ctx, witness),
	)
}

func givePublicAddress(settings program.Settings) { settings[publicAddressSetting] = publicAddress }

// protectedResource is what RFC 9728 lets an application read.
type protectedResource struct {
	Resource string   `json:"resource"`
	Services []string `json:"authorization_servers"`
}

// tellsWhereToSignIn follows the steps of an application that knows only the address of the tools.
func tellsWhereToSignIn(ctx context.Context, server companyServer) error {
	refused := application{client: server.client}.send(ctx, mcp.ListOf(mcp.July2026))

	path, err := signInPathOf(refused)
	if err != nil {
		return err
	}

	var said protectedResource

	answer := server.client.Get(ctx, path)
	err = answer.Read(http.StatusOK, &said)

	if err == nil &&
		(said.Resource != publicAddress+mcp.Path || !slices.Contains(said.Services, server.company.Address())) {
		err = answer.Wrong("the application needs %s and the company %s", publicAddress+mcp.Path, server.company.Address())
	}

	token, signErr := server.company.NewAccessToken("ada", depotAudience).Sign()
	ada := application{server.client, map[string]string{"Authorization": "Bearer " + token}}
	shown, useErr := ada.uses(ctx, "showSender", nil)

	return errors.Join(err, signErr, ada.seesOnly(ctx, "showSender"), useErr, saysAll(shown, "ada"))
}

// signInPathOf reads in a refusal where the application learns which service to use.
func signInPathOf(refused api.Answer) (string, error) {
	if err := isUnauthenticated(refused); err != nil {
		return "", err
	}

	written := refused.Headers.Get("WWW-Authenticate")
	found := regexp.MustCompile(`(?i)^Bearer\b.*\bresource_metadata="([^"]+)"`).FindStringSubmatch(written)

	if found == nil || !strings.HasPrefix(found[1], publicAddress+"/") {
		return "", refused.Wrong("WWW-Authenticate is %q, expected resource_metadata at %s", written, publicAddress)
	}

	return strings.TrimPrefix(found[1], publicAddress), nil
}
