package checks

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/openid"
	"github.com/orbelhq/conformance/program"
	"github.com/orbelhq/conformance/smtp"
)

const (
	senderAddress     = "/v1/sender"
	teamSenderAddress = "/v1/team-sender"
	visitorAddress    = "/v1/visitor"

	// teamMember is the only user that the guard of the witness lets in.
	teamMember = "grace"

	depotAudience  = "depot"
	companySetting = "COMPANY_LOGIN_URL"
)

// jwtPackage gives the checks of the package `jwt`.
func jwtPackage() []Check {
	return slices.Concat(outsideAccountStarts(), companyTokens(), companyRefusalReasons(), companyKeys())
}

// companyServer is a running server of the witness `jwt`, whose users have their account in the service of a company.
type companyServer struct {
	projectServer

	company *openid.Company
}

func onJWTWitness(run func(context.Context, Witness) error) func(context.Context, Witness) error {
	return onWitnessIn("jwt", run)
}

// onCompanyServer gives a check its own server, and its own company.
func onCompanyServer(run func(context.Context, companyServer) error) func(context.Context, Witness) error {
	return onCompanyServerWith(keepSettings, run)
}

func onCompanyServerWith(
	change func(program.Settings), run func(context.Context, companyServer) error,
) func(context.Context, Witness) error {
	return onJWTWitness(onSQLiteProject(withCompany(change, run)))
}

func withCompany(
	change func(program.Settings), run func(context.Context, companyServer) error,
) func(context.Context, project) error {
	return func(ctx context.Context, own project) error {
		authority, err := smtp.NewAuthority()
		certificate, certificateErr := authority.CertificateFor("127.0.0.1")
		trusted := filepath.Join(own.program.Directory, "authority.pem")

		err = errors.Join(err, certificateErr, os.WriteFile(trusted, authority.PEM(), 0o600))
		if err != nil {
			return err
		}

		company, err := openid.StartCompany(certificate)
		defer company.Leave()

		if err != nil {
			return err
		}

		settings := settingsOfCompany(company)
		settings["SSL_CERT_FILE"] = trusted
		change(settings)

		return own.withServer(ctx, settings, func(ctx context.Context, server projectServer) error {
			return run(ctx, companyServer{server, company})
		})
	}
}

func settingsOfCompany(company *openid.Company) program.Settings {
	settings := privateHosts(company.Host())
	settings[companySetting] = company.Address()

	return settings
}

func requestWithToken(path, token string) api.Request {
	return api.Request{
		Method: http.MethodGet, Path: path, Headers: map[string]string{"Authorization": "Bearer " + token},
	}
}

// askAs calls an address that is not public, as this user of the company.
func (s companyServer) askAs(ctx context.Context, user string) api.Answer {
	return s.askAt(ctx, senderAddress, user)
}

func (s companyServer) askAt(ctx context.Context, path, user string) api.Answer {
	signed, err := s.company.NewAccessToken(user, depotAudience).Sign()
	if err != nil {
		return api.Failed(err)
	}

	return s.client.Send(ctx, requestWithToken(path, signed))
}

// askChanged is a call by Ada, with a token that this function changes before the company signs.
func (s companyServer) askChanged(ctx context.Context, change func(*openid.Token)) api.Answer {
	token := s.company.NewAccessToken("ada", depotAudience)
	change(token)

	signed, err := token.Sign()
	if err != nil {
		return api.Failed(err)
	}

	return s.askWith(ctx, signed)
}

// knows checks that the action receives the identifier that the company gives.
func (s companyServer) knows(ctx context.Context, user string) error {
	return isAnsweredTo(user, s.askAs(ctx, user))
}

func isAnsweredTo(user string, answer api.Answer) error {
	id, err := textOf(answer, http.StatusOK, "id")
	if err == nil && id != user {
		err = answer.Wrong("the user is %q, expected %q", id, user)
	}

	return err
}

// startWithoutCompany gives every setting that the project needs. Nobody calls the company.
func startWithoutCompany(more program.Settings) program.Settings {
	settings := program.Settings{companySetting: "https://login.company.example/realms/staff"}
	maps.Copy(settings, more)

	return settings
}
