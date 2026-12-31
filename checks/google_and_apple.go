package checks

import (
	"context"
	"maps"
	"net/http"
	"slices"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/openid"
	"github.com/orbelhq/conformance/program"
)

const (
	accountLinks     = "/v1/account-links"
	providerNonces   = "/v1/id-token-nonces"
	providerSessions = "/v1/id-token-sessions"

	googleApplication      = "123-web.apps.googleusercontent.com"
	googlePhoneApplication = "123-phone.apps.googleusercontent.com"
	appleApplication       = "com.example.dinners"
	applePhoneApplication  = "com.example.dinners.phone"
)

// serverWithProviders is a running server whose users sign in with Google and Apple. It has one user, `memberEmail`.
type serverWithProviders struct {
	authServer

	google, apple *openid.Provider
	appleGrants   *openid.AppleGrants
}

// googleAndAppleChecks have more time than the others: some wait until nobody else uses the providers.
func googleAndAppleChecks() []Check {
	const limit = 10 * time.Minute

	providers := new(sharedProviders)
	all := slices.Concat(
		providers.providerStarts(), providers.tokenRefusals(), providers.nonces(), providers.publishedKeys(),
		providers.firstSignIns(), providers.accountLinks(), providers.linkLimits(), providers.deviceChecks(),
		providers.lastSignInMethods(), providers.linksOfSuspendedUsers(),
		providers.erasedUsers(), providers.appleTokens(), providers.appleNotices(),
		providers.linksWithMFA(), providers.sharedSignInLimits(),
	)

	for number := range all {
		all[number].Limit = limit
	}

	return all
}

func onProviderWitness(run func(context.Context, Witness) error) func(context.Context, Witness) error {
	return onWitnessIn("auth/google-and-apple", run)
}

func (s *sharedProviders) onServer(
	run func(context.Context, serverWithProviders) error,
) func(context.Context, Witness) error {
	return onProviderWitness(onSQLiteProject(s.withServer(run)))
}

func (s *sharedProviders) onEachDatabase(check Check, run func(context.Context, serverWithProviders) error) []Check {
	return eachOn(onProviderWitness, onEachDatabase(check, s.withServer(run)))
}

func (s *sharedProviders) withServer(
	run func(context.Context, serverWithProviders) error,
) func(context.Context, project) error {
	return s.withChangedServer(keepSettings, run)
}

func (s *sharedProviders) withChangedServer(
	change func(program.Settings), run func(context.Context, serverWithProviders) error,
) func(context.Context, project) error {
	return func(ctx context.Context, own project) error {
		return s.together(ctx, func(providers trustedProviders) error {
			return providers.serve(change, run)(ctx, own)
		})
	}
}

func (p trustedProviders) serve(
	change func(program.Settings), run func(context.Context, serverWithProviders) error,
) func(context.Context, project) error {
	return p.serveEmpty(change, func(ctx context.Context, server serverWithProviders) error {
		return afterCreatingTheMember(func(ctx context.Context, created authServer) error {
			server.authServer = created

			return run(ctx, server)
		})(ctx, server.authServer)
	})
}

// serveEmpty gives a server without `memberEmail`.
func (p trustedProviders) serveEmpty(
	change func(program.Settings), run func(context.Context, serverWithProviders) error,
) func(context.Context, project) error {
	return func(ctx context.Context, own project) error {
		settings, err := providerSettings(p.AppleGrants.Team)
		if err != nil {
			return err
		}

		change(settings)

		return withAuthServerTrusting(p.authority, settings, func(ctx context.Context, server authServer) error {
			return run(ctx, serverWithProviders{server, p.Google, p.Apple, p.AppleGrants})
		})(ctx, own)
	}
}

// providerSettings gives two applications for each provider, and what Apple gave to the project.
func providerSettings(team openid.AppleTeam) (program.Settings, error) {
	hosts := openid.Hosts()
	for number, host := range hosts {
		hosts[number] = host + ":443"
	}

	settings := privateHosts(hosts...)
	key, err := team.PrivateKey()

	maps.Copy(settings, program.Settings{
		"GOOGLE_CLIENT_IDS": googleApplication + "," + googlePhoneApplication,
		"APPLE_CLIENT_IDS":  appleApplication + "," + applePhoneApplication,
		"APPLE_TEAM_ID":     team.ID, "APPLE_KEY_ID": team.KeyID, "APPLE_PRIVATE_KEY": key,
	})

	return settings, err
}

// identity is who somebody is for Google or for Apple, and the application where this person pressed the button.
type identity struct {
	provider             *openid.Provider
	subject, application string
	// email is what the token says of it, and nothing without one.
	email map[string]any
}

func (s serverWithProviders) onGoogle(subject string) identity {
	return identity{provider: s.google, subject: subject, application: googleApplication}
}

func (s serverWithProviders) onApple(subject string) identity {
	return identity{provider: s.apple, subject: subject, application: appleApplication}
}

// withEmail adds an email that the provider verified once.
func (i identity) withEmail(email string) identity {
	i.email = map[string]any{"email": email, "email_verified": true}

	return i
}

// withCompanyEmail adds an email of a company whose mailboxes Google keeps.
func (i identity) withCompanyEmail(email, company string) identity {
	i = i.withEmail(email)
	i.email["hd"] = company

	return i
}

func (i identity) tokenWith(nonce string) *openid.IDToken {
	token := i.provider.NewToken(i.subject, i.application, nonce)
	maps.Copy(token.Claims, i.email)

	return token
}

type givenNonce struct {
	Nonce     string    `json:"nonce"`
	ExpiresAt time.Time `json:"expiresAt"`
}

func (s serverWithProviders) askForNonce(ctx context.Context) (givenNonce, error) {
	var given givenNonce

	err := s.client.Post(ctx, providerNonces, "").Read(http.StatusCreated, &given)

	return given, err
}

// receiveToken does what the button of a provider does, with a new nonce.
func (s serverWithProviders) receiveToken(ctx context.Context, who identity) (string, error) {
	given, err := s.askForNonce(ctx)
	if err != nil {
		return "", err
	}

	return who.tokenWith(given.Nonce).Sign()
}

func (s serverWithProviders) sendToken(ctx context.Context, token string) api.Answer {
	return s.client.Post(ctx, providerSessions, tokenBody(token))
}

func tokenBody(token string) string { return objectOf(field("idToken", token)) }

func (s serverWithProviders) signInAs(ctx context.Context, who identity) api.Answer {
	token, err := s.receiveToken(ctx, who)
	if err != nil {
		return api.Failed(err)
	}

	return s.sendToken(ctx, token)
}

func (s serverWithProviders) openSessionAs(ctx context.Context, who identity) (user, error) {
	return user{client: s.client}.withTokenOf(s.signInAs(ctx, who))
}

// link adds the account of the provider to the account that is open.
func (s serverWithProviders) link(ctx context.Context, owner user, who identity) api.Answer {
	token, err := s.receiveToken(ctx, who)
	if err != nil {
		return api.Failed(err)
	}

	return owner.sendLink(ctx, token)
}

func (u user) sendLink(ctx context.Context, token string) api.Answer {
	return u.send(ctx, http.MethodPost, accountLinks, tokenBody(token))
}

func isWrongToken(answer api.Answer) error {
	return answer.RefusesWith(http.StatusUnauthorized, "wrong_id_token")
}
