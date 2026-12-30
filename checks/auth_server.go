package checks

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
	"github.com/orbelhq/conformance/smtp"
)

const (
	otps            = "/v1/otps"
	otpSessions     = "/v1/otp-sessions"
	forgotPasswords = "/v1/password/forgot"
	resetPasswords  = "/v1/password/reset"

	unknownEmail   = "nobody@example.com"
	nameOfService  = "Dinners"
	authKey        = "the-key-of-the-codes-of-32-chars"
	codeAges       = "ages/codes.sql"
	lifetimeOfCode = 10 * time.Minute
)

// authServer is a running server of the witness `auth`. It has one user, `memberEmail`.
type authServer struct {
	serverWithMail
}

// authPackage gives the checks of the package `auth`.
func authPackage() []Check {
	return slices.Concat(
		authStarts(), emailCodes(), codeRequests(), codeSecrets(), passwordResets(), emailChanges(), recentSignIns(),
		authIdempotencyKeys(), devicePINs(), pinChanges(), secondProofs(), appSecrets(),
		waitingSignIns(), firstApps(), mailboxProofs(), mfaChanges(),
	)
}

func onAuthWitness(run func(context.Context, Witness) error) func(context.Context, Witness) error {
	return onWitnessIn("auth", run)
}

// onAuthServer gives a check its own server with codes by e-mail, on a new SQLite file. Its worker runs.
func onAuthServer(
	settings program.Settings, run func(context.Context, authServer) error,
) func(context.Context, Witness) error {
	return onAuthWitness(onSQLiteProject(withAuthServer(settings, whileCodesLeave(run))))
}

func onEachDatabaseWithAuth(check Check, run func(context.Context, authServer) error) []Check {
	return eachOn(onAuthWitness, onEachDatabase(check, withAuthServer(nil, whileCodesLeave(run))))
}

func withAuthServer(
	settings program.Settings, run func(context.Context, authServer) error,
) func(context.Context, project) error {
	return withEmptyAuthServer(settings, func(ctx context.Context, server authServer) error {
		return errors.Join(
			server.createUser(ctx, field("email", memberEmail), field("password", program.UserPassword)),
			run(ctx, server),
		)
	})
}

// withEmptyAuthServer gives a server without `memberEmail`.
func withEmptyAuthServer(
	settings program.Settings, run func(context.Context, authServer) error,
) func(context.Context, project) error {
	return func(ctx context.Context, own project) error {
		trusted, err := smtp.NewAuthority()
		if err != nil {
			return err
		}

		maps.Copy(own.settings, authSettings())
		maps.Copy(own.settings, settings)

		return own.withMailServer(ctx, trustedMail(trusted), func(ctx context.Context, mailed serverWithMail) error {
			return run(ctx, authServer{mailed})
		})
	}
}

func authSettings() program.Settings {
	return program.Settings{"AUTH_KEY": authKey, "SERVICE_NAME": nameOfService}
}

// whileCodesLeave runs the worker, which sends the e-mails.
func whileCodesLeave(run func(context.Context, authServer) error) func(context.Context, authServer) error {
	return func(ctx context.Context, server authServer) error {
		return server.whileWorkerRuns(ctx, func() error { return run(ctx, server) })
	}
}

func (s authServer) createUser(ctx context.Context, fields ...string) error {
	_, err := s.createIdentifiedUser(ctx, fields...)

	return err
}

func (s authServer) createIdentifiedUser(ctx context.Context, fields ...string) (string, error) {
	return textOf(s.client.Post(ctx, users, objectOf(fields...)), http.StatusCreated, "id")
}

// codeRequest is the answer to a person who asks for a code.
type codeRequest struct {
	ID        string    `json:"id"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// emailedCode is a code, with the identifier of the request that sent it.
type emailedCode struct{ requestID, digits string }

func (s authServer) askForCode(ctx context.Context, path, email string) api.Answer {
	return s.client.Post(ctx, path, objectOf(field("email", email)))
}

// receiveCode asks for a code for `memberEmail`, and reads it.
func (s authServer) receiveCode(ctx context.Context, path string) (emailedCode, error) {
	return s.receiveCodeAt(ctx, memberEmail, func() api.Answer { return s.askForCode(ctx, path, memberEmail) })
}

// receiveCodeAt reads the code in the e-mail that arrives next at this address.
func (s authServer) receiveCodeAt(ctx context.Context, email string, ask func() api.Answer) (emailedCode, error) {
	received := len(s.triesFor(email))

	var request codeRequest
	if err := ask().Read(http.StatusAccepted, &request); err != nil {
		return emailedCode{}, err
	}

	tries, err := s.waitForTries(ctx, received+1, email)
	if err != nil {
		return emailedCode{}, err
	}

	digits, err := codeIn(tries[received])

	return emailedCode{request.ID, digits}, err
}

// codeIn gives the only group of 8 digits of an e-mail.
func codeIn(sent smtp.Try) (string, error) {
	found, err := codesIn(sent)
	if err != nil {
		return "", err
	}

	if len(found) != 1 {
		return "", fmt.Errorf("the e-mail holds the codes %q, expected only one", found)
	}

	return found[0], nil
}

func codesIn(sent smtp.Try) ([]string, error) {
	message, err := sent.Read()

	return regexp.MustCompile(`\b\d{8}\b`).FindAllString(message.Text, -1), err
}

// wrong gives another code of the same request.
func (c emailedCode) wrong() emailedCode {
	last := len(c.digits) - 1
	c.digits = c.digits[:last] + string('0'+(c.digits[last]-'0'+1)%10)

	return c
}

func (c emailedCode) body(more ...string) string {
	return objectOf(append([]string{field("id", c.requestID), field("code", c.digits)}, more...)...)
}

func (s authServer) signInWith(ctx context.Context, code emailedCode) api.Answer {
	return s.client.Post(ctx, otpSessions, code.body())
}

// resetPassword chooses `replacementPassword`.
func (s authServer) resetPassword(ctx context.Context, code emailedCode) api.Answer {
	return s.client.Post(ctx, resetPasswords, code.body(field("newPassword", replacementPassword)))
}

func (s authServer) userWithPassword(email, password string) user {
	return user{client: s.client, email: email, password: password}
}

func isWrongCode(answer api.Answer) error {
	return answer.RefusesWith(http.StatusUnauthorized, "wrong_code")
}
