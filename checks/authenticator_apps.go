package checks

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"
)

const (
	authenticators = "/v1/authenticators"
	mfaSessions    = "/v1/mfa-sessions"

	// secondsPerCode is the time between two codes of an app.
	secondsPerCode = 30
)

// authenticatorApp is what the core gives once, when a user adds the app.
type authenticatorApp struct {
	Secret        string   `json:"secret"`
	URI           string   `json:"uri"`
	RecoveryCodes []string `json:"recoveryCodes"`

	key *otp.Key
}

func readAuthenticatorApp(answer api.Answer) (authenticatorApp, error) {
	var added authenticatorApp

	if err := answer.Read(http.StatusCreated, &added); err != nil {
		return added, err
	}

	key, err := otp.NewKeyFromURL(added.URI)
	added.key = key

	if err != nil || !added.hasRightURI() {
		return added, answer.Wrong("uri does not give this secret, with 6 digits every 30 seconds: %q", added.URI)
	}

	return added, nil
}

func (a authenticatorApp) hasRightURI() bool {
	return a.key.Type() == "totp" && a.key.Secret() == a.Secret &&
		a.key.Digits() == otp.DigitsSix && a.key.Period() == secondsPerCode
}

const (
	codeBefore = -1
	codeNow    = 0
	codeAfter  = 1
)

func (a authenticatorApp) waitForCode(ctx context.Context, periods int) (string, error) {
	codes, err := a.waitForCodes(ctx, periods)

	return codes[periods], err
}

// waitForCodes gives the codes of the app, each some periods before or after this moment. It first waits when this
// moment is about to end: the core must read the codes during the same period.
func (a authenticatorApp) waitForCodes(ctx context.Context, periods ...int) (map[int]string, error) {
	const (
		margin = 8 * time.Second
		period = secondsPerCode * time.Second
	)

	if left := time.Until(time.Now().Truncate(period).Add(period)); left < margin {
		if err := sleep(ctx, left); err != nil {
			return nil, err
		}
	}

	moment := time.Now()
	codes := map[int]string{}

	for _, count := range periods {
		code, err := totp.GenerateCodeCustom(a.Secret, moment.Add(time.Duration(count)*period), totp.ValidateOpts{
			Period: secondsPerCode, Digits: a.key.Digits(), Algorithm: a.key.Algorithm(),
		})
		if err != nil {
			return nil, err
		}

		codes[count] = code
	}

	return codes, nil
}

// waitingSignIn is the answer to a right first proof: the session opens with the second one.
type waitingSignIn struct {
	Step                string    `json:"step"`
	Token               string    `json:"mfaToken"`
	ExpiresAt           time.Time `json:"expiresAt"`
	NeedsEnrollmentCode bool      `json:"needsEnrollmentCode"`
	// SessionToken stays empty: only the second proof opens the session.
	SessionToken string `json:"token"`
}

func (w waitingSignIn) asksFor(step string) bool {
	return w.Step == step && w.Token != "" && w.SessionToken == "" && time.Now().Before(w.ExpiresAt)
}

// readWaitingSignIn wants this step, and no session.
func readWaitingSignIn(answer api.Answer, step string) (waitingSignIn, error) {
	var waiting waitingSignIn

	err := answer.Read(http.StatusAccepted, &waiting)
	if err == nil && !waiting.asksFor(step) {
		err = answer.Wrong("expected the step %q, an mfaToken that is still good, and no session", step)
	}

	return waiting, err
}

func (s authServer) giveSecondProof(ctx context.Context, waiting waitingSignIn, code string) api.Answer {
	return s.client.Send(ctx, secondProof(waiting, code))
}

func secondProof(waiting waitingSignIn, code string) api.Request {
	return api.Request{
		Method: http.MethodPost, Path: mfaSessions, Body: objectOf(field("mfaToken", waiting.Token), field("code", code)),
	}
}

func (s authServer) addApp(ctx context.Context, waiting waitingSignIn, teamCode ...string) api.Answer {
	fields := []string{field("mfaToken", waiting.Token)}
	for _, code := range teamCode {
		fields = append(fields, field("enrollmentCode", code))
	}

	return s.client.Post(ctx, authenticators, objectOf(fields...))
}

// userWithApp has an authenticator app, and the session that it opened.
type userWithApp struct {
	user

	server authServer
	app    authenticatorApp
}

func (s authServer) addAppOfMember(ctx context.Context) (userWithApp, error) {
	return s.addFirstApp(ctx, s.member())
}

// addFirstApp signs in with the password of a user, and adds its first app. The code of the team can be given too.
func (s authServer) addFirstApp(ctx context.Context, owner user, teamCode ...string) (userWithApp, error) {
	added := userWithApp{user: owner, server: s}

	waiting, err := readWaitingSignIn(owner.signIn(ctx), "totp_enrollment")
	if err != nil {
		return added, err
	}

	if waiting.NeedsEnrollmentCode != (len(teamCode) > 0) {
		return added, fmt.Errorf("needsEnrollmentCode is wrong: %+v, and the team gave %q", waiting, teamCode)
	}

	if added.app, err = readAuthenticatorApp(s.addApp(ctx, waiting, teamCode...)); err != nil {
		return added, err
	}

	code, err := added.app.waitForCode(ctx, codeBefore)
	if err != nil {
		return added, err
	}

	added.user, err = owner.withTokenOf(s.giveSecondProof(ctx, waiting, code))

	return added, err
}

// giveFirstProof signs in with the password.
func (u userWithApp) giveFirstProof(ctx context.Context) (waitingSignIn, error) {
	return readWaitingSignIn(u.signIn(ctx), "totp")
}

// signInWithCode gives the password, then this code.
func (u userWithApp) signInWithCode(ctx context.Context, code string) api.Answer {
	waiting, err := u.giveFirstProof(ctx)
	if err != nil {
		return api.Failed(err)
	}

	return u.server.giveSecondProof(ctx, waiting, code)
}

func (a authenticatorApp) hasTenRecoveryCodes() error {
	const expected = 10

	different := map[string]bool{}
	for _, code := range a.RecoveryCodes {
		different[code] = true
	}

	if len(different) != expected {
		return fmt.Errorf("the recovery codes are %q, expected %d different ones", a.RecoveryCodes, expected)
	}

	return nil
}
