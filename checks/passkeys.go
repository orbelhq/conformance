package checks

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
	"github.com/orbelhq/conformance/webauthn"
)

const (
	passkeys = "/v1/passkeys"

	passkeyDomainSetting = "PASSKEY_DOMAIN"
	nameOfPasskey        = "Phone of Ada"
	domainOfPasskeys     = "example.com"
	siteInTheDomain      = "https://team.example.com"
	siteOutsideTheDomain = "https://example.org"
	siteWithAnAlikeName  = "https://notexample.com"

	androidCertificate = "14:6D:E9:83:C5:73:06:50:D8:EE:B9:95:2F:34:FC:64:16:A0:83:42:E6:1D:BE:A8:8A:04:96:B2:3F:CF:44:E5"
	// androidApp is how the Credential Manager of Android names the app that has this certificate.
	androidApp = "android:apk-key-hash:FG3pg8VzBlDY7rmVLzT8ZBagg0LmHb6oigSWsj_PROU"
)

// passkeyChecks gives the checks of the project whose users add passkeys.
func passkeyChecks() []Check {
	return slices.Concat(
		onEachDatabaseWithPasskeys(
			Check{Says: "adds a passkey to the account that is open, then signs in with it without saying who",
				Rules: []string{"J46", "J48", "J21"}, Step: 11},
			signsInWithAPasskey,
		),
		passkeyRefusals(), passkeyRequests(), passkeyOwners(), passkeyStarts(),
	)
}

func passkeySettings() program.Settings {
	return program.Settings{
		passkeyDomainSetting:           domainOfPasskeys,
		"ALLOWED_ORIGINS":              siteInTheDomain + "," + siteOutsideTheDomain + "," + siteWithAnAlikeName,
		"PASSKEY_ANDROID_CERTIFICATES": androidCertificate,
	}
}

func onPasskeyWitness(run func(context.Context, Witness) error) func(context.Context, Witness) error {
	return onWitnessIn("auth/passkeys", run)
}

func onPasskeyServer(run func(context.Context, authServer) error) func(context.Context, Witness) error {
	return onPasskeyWitness(onSQLiteProject(withAuthServer(passkeySettings(), run)))
}

func onEachDatabaseWithPasskeys(check Check, run func(context.Context, authServer) error) []Check {
	return eachOn(onPasskeyWitness, onEachDatabase(check, withAuthServer(passkeySettings(), run)))
}

// passkeyRequest is what a passkey signs, to be added or to sign in.
type passkeyRequest struct {
	ID        string    `json:"id"`
	Options   string    `json:"options"`
	ExpiresAt time.Time `json:"expiresAt"`

	read webauthn.Options
}

func readPasskeyRequest(answer api.Answer) (passkeyRequest, error) {
	var (
		request passkeyRequest
		err     error
	)

	if err = answer.Read(http.StatusCreated, &request); err == nil {
		request.read, err = webauthn.ReadOptions(request.Options)
	}

	return request, err
}

func (u user) requestNewPasskey(ctx context.Context) (passkeyRequest, error) {
	return readPasskeyRequest(u.askForNewPasskey(ctx))
}

func (u user) askForNewPasskey(ctx context.Context) api.Answer {
	return u.send(ctx, http.MethodPost, "/v1/passkey-registrations", "")
}

func (s authServer) requestPasskeySignIn(ctx context.Context) (passkeyRequest, error) {
	return readPasskeyRequest(s.client.Post(ctx, "/v1/passkey-challenges", ""))
}

func (r passkeyRequest) body(credential string, more ...string) string {
	return objectOf(append(more, field("id", r.ID), field("credential", credential))...)
}

// prepareNewPasskey gives what an honest device answers to the request.
func (u user) prepareNewPasskey(ctx context.Context) (passkeyRequest, webauthn.Ceremony, error) {
	request, err := u.requestNewPasskey(ctx)
	if err != nil {
		return request, webauthn.Ceremony{}, err
	}

	ceremony, err := request.read.Creation()

	return request, ceremony, err
}

func (u user) answerWith(
	ctx context.Context, passkey *webauthn.Passkey, request passkeyRequest, ceremony webauthn.Ceremony,
) api.Answer {
	credential, err := passkey.Create(ceremony)
	if err != nil {
		return api.Failed(err)
	}

	return u.sendNewPasskey(ctx, request, credential)
}

func (u user) sendNewPasskey(ctx context.Context, request passkeyRequest, credential string) api.Answer {
	return u.send(ctx, http.MethodPost, passkeys, request.body(credential, field("name", nameOfPasskey)))
}

// addPasskey does what an honest browser and an honest device do.
func (u user) addPasskey(ctx context.Context) (*webauthn.Passkey, error) {
	passkey, answer := u.addChangedPasskey(ctx, unchanged)

	return passkey, answer.Is(http.StatusCreated)
}

// addPasskey signs in with the password of the member, then adds a passkey.
func (s authServer) addPasskey(ctx context.Context) (user, *webauthn.Passkey, error) {
	member, err := s.member().openSession(ctx)
	if err != nil {
		return member, nil, err
	}

	passkey, err := member.addPasskey(ctx)

	return member, passkey, err
}

func (s authServer) addTeammateWithPasskey(ctx context.Context) (user, error) {
	teammate, err := s.addTeammate(ctx)
	if err != nil {
		return teammate, err
	}

	_, err = teammate.addPasskey(ctx)

	return teammate, err
}

// addTeammate creates a second user, and opens a session of this user.
func (s authServer) addTeammate(ctx context.Context) (user, error) {
	err := s.createUser(ctx, field("email", teammateEmail), field("password", program.UserPassword))
	teammate, signInErr := s.userWithPassword(teammateEmail, program.UserPassword).openSession(ctx)

	return teammate, errors.Join(err, signInErr)
}

func (s authServer) signInWithPasskey(ctx context.Context, passkey *webauthn.Passkey) api.Answer {
	return s.signInChanged(ctx, passkey, unchanged)
}

func unchanged(*webauthn.Ceremony) {}

func (s authServer) signRequest(
	ctx context.Context, passkey *webauthn.Passkey, request passkeyRequest,
) api.Answer {
	credential, err := passkey.Sign(request.read.SignIn())
	if err != nil {
		return api.Failed(err)
	}

	return s.sendSignature(ctx, request, credential)
}

func (s authServer) sendSignature(ctx context.Context, request passkeyRequest, credential string) api.Answer {
	return s.client.Send(ctx, request.signedBy(credential))
}

func (r passkeyRequest) signedBy(credential string) api.Request {
	return api.Request{Method: http.MethodPost, Path: "/v1/passkey-sessions", Body: r.body(credential)}
}

func isWrongPasskey(answer api.Answer) error {
	return answer.RefusesWith(http.StatusUnauthorized, "wrong_passkey")
}

// signsInWithAPasskey has another user, who has a passkey too.
func signsInWithAPasskey(ctx context.Context, server authServer) error {
	member, passkey, err := server.addPasskey(ctx)
	_, otherErr := server.addTeammateWithPasskey(ctx)

	if err = errors.Join(err, otherErr); err != nil {
		return err
	}

	again, err := member.withTokenOf(server.signInWithPasskey(ctx, passkey))
	if err != nil {
		return err
	}

	return errors.Join(again.isSignedInBy(ctx, "passkey"), again.hasSessions(ctx, 2), member.hasSessions(ctx, 2))
}
