package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/orbelhq/conformance/openid"
	"github.com/orbelhq/conformance/program"
)

// outsideAccountStarts checks what stops a project whose users have their account elsewhere, and what does not.
func outsideAccountStarts() []Check {
	return []Check{
		{Says: "refuses to start without the name of the API in the service of the company",
			Rules: []string{"J65"}, Step: 14, Run: refusesOutsideAccounts("no-audience", nil, "OutsideAccounts")},
		{Says: "refuses to start when the name of the API in the service of the company is empty",
			Rules: []string{"J65"}, Step: 14, Run: refusesOutsideAccounts("empty-audience", nil, "OutsideAccounts")},
		{Says: "refuses to start with the accounts of a company and an action that opens a session",
			Rules: []string{"J66"}, Step: 14, Run: refusesOutsideAccounts("sign-in", nil, "OutsideAccounts")},
		{Says: "refuses to start with two companies",
			Rules: []string{"J72"}, Step: 14, Run: refusesOutsideAccounts(
				"two-companies", program.Settings{"PARTNER_LOGIN_URL": "https://login.partner.example"}, "OutsideAccounts")},
		{Says: "refuses to start with the accounts of a company and a route that asks for a recent sign in",
			Rules: []string{"J70", "J30"}, Step: 14, Run: refusesOutsideAccounts("recent-login", nil, senderAddress)},
		{Says: "refuses to start with the accounts of a company and a route that accepts an API key",
			Rules: []string{"J70"}, Step: 14, Run: refusesOutsideAccounts("api-keys", apiKeySettings(), senderAddress)},
		{Says: "refuses to start with the accounts of a company and a route that accepts a signed request",
			Rules: []string{"J70", "J57"}, Step: 14,
			Run: refusesOutsideAccounts("signed-requests", apiKeySettings(), senderAddress)},
		{Says: "refuses to start with the accounts of a company and pushes, unless the project keeps the phones itself",
			Rules: []string{"J70", "B33"}, Step: 14, Run: onJWTWitness(asksForTheProjectToKeepThePhones)},
		{Says: "refuses to start without the address of the company, or with one that is not in https",
			Rules: []string{"J69", "P2"}, Step: 14, Run: onJWTWitness(refusesWrongCompanyAddresses)},
		{Says: "accepts a company without https on the machine of a developer",
			Rules: []string{"J69"}, Step: 14, Run: onJWTWitness(onSQLiteProject(acceptsHTTPOnDeveloperMachine))},
		{Says: "starts and answers everybody while the company is silent, and says that it does not answer",
			Rules: []string{"J68"}, Step: 14, Run: onJWTWitness(onSQLiteProject(startsWithASilentCompany))},
	}
}

// refusesOutsideAccounts starts a project of the folder `jwt/faults`. Its settings are right.
func refusesOutsideAccounts(
	name string, settings program.Settings, says ...string,
) func(context.Context, Witness) error {
	return onJWTWitness(refusesFaultyWitness(name, startRefusal{startWithoutCompany(settings), says}))
}

// asksForTheProjectToKeepThePhones also starts the project that does it, with the same company of pushes.
func asksForTheProjectToKeepThePhones(ctx context.Context, witness Witness) error {
	settings := startWithoutCompany(program.Settings{"ALPHA_PUSH_URL": "https://push.example"})

	return errors.Join(
		refusesFaultyWitness("pushes", startRefusal{settings, []string{"PushAddresses"}})(ctx, witness),
		onWitnessIn("own-phones", onNewSQLiteServer(settings, func(ctx context.Context, server *program.Server) error {
			return isUnauthenticated(Witness{Server: server}.API().Get(ctx, senderAddress))
		}))(ctx, witness),
	)
}

func refusesWrongCompanyAddresses(ctx context.Context, witness Witness) error {
	return checkEach(map[string]program.Settings{
		"absent":                        {},
		"in http":                       {companySetting: "http://login.company.example/realms/staff"},
		"the secret of another setting": {companySetting: misplacedValue},
		"without a scheme":              {companySetting: "login.company.example/realms/staff"},
		"on this machine in http": {
			companySetting: "http://127.0.0.1:9/realms/staff", privateHostsSetting: "127.0.0.1:9",
		},
	}, func(settings program.Settings) error {
		return startRefusal{settings, []string{companySetting}}.check(ctx, witness)
	})
}

func acceptsHTTPOnDeveloperMachine(ctx context.Context, own project) error {
	company, err := openid.StartCompany()
	defer company.Leave()

	if err != nil {
		return err
	}

	settings := settingsOfCompany(company)
	settings["ENVIRONMENT"] = "local"

	return own.withServer(ctx, settings, func(ctx context.Context, server projectServer) error {
		return companyServer{server, company}.knows(ctx, "ada")
	})
}

// startsWithASilentCompany counts who stopped waiting: a server that waits at its start gives up before it is ready.
func startsWithASilentCompany(ctx context.Context, own project) error {
	company, err := openid.StartCompany()
	defer company.Leave()

	if err != nil {
		return err
	}

	company.StopAnswering()

	settings := settingsOfCompany(company)
	settings["ENVIRONMENT"] = "local"

	return own.withServer(ctx, settings, func(ctx context.Context, server projectServer) error {
		if count := company.GivenUp(); count > 0 {
			return fmt.Errorf("the core waited for the company %d times before it was ready", count)
		}

		return errors.Join(
			server.client.Get(ctx, visitorAddress).Is(http.StatusOK),
			hasNoKeys(companyServer{server, company}.askAs(ctx, "ada")),
			server.client.Get(ctx, visitorAddress).Is(http.StatusOK),
		)
	})
}
