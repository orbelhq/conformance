package checks

import (
	"context"
	"errors"
	"maps"
	"net/http"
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
	all := slices.Concat(
		authStarts(), emailCodes(), codeRequests(), codeSecrets(), passwordResets(), emailChanges(), recentSignIns(),
		authIdempotencyKeys(), devicePINs(), pinChanges(), secondProofs(), appSecrets(),
		waitingSignIns(), firstApps(), mfaResets(), mailboxProofs(), mfaChanges(), rollingKeyChanges(),
		smsStarts(), smsRequests(), smsCodes(), phoneChanges(), takenPhones(), smsSecrets(), newAccounts(), projectSignIns(),
		passkeyChecks(), sharedSignInLimits(), googleAndAppleChecks(),
	)

	for number := range all {
		all[number].OfAuthPackage = true
	}

	return all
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
	return withEmptyAuthServer(settings, afterCreatingTheMember(run))
}

func afterCreatingTheMember(run func(context.Context, authServer) error) func(context.Context, authServer) error {
	return func(ctx context.Context, server authServer) error {
		return errors.Join(
			server.createUser(ctx, field("email", memberEmail), field("password", program.UserPassword)),
			run(ctx, server),
		)
	}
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

		return withAuthServerTrusting(trusted, settings, run)(ctx, own)
	}
}

func withAuthServerTrusting(
	trusted smtp.Authority, settings program.Settings, run func(context.Context, authServer) error,
) func(context.Context, project) error {
	return func(ctx context.Context, own project) error {
		maps.Copy(own.settings, authSettings())
		maps.Copy(own.settings, settings)

		return own.withMailServer(ctx, trustedMailService(trusted), func(ctx context.Context, mailed serverWithMail) error {
			return run(ctx, authServer{mailed})
		})
	}
}

func authSettings() program.Settings {
	return program.Settings{"AUTH_KEY": authKey, "SERVICE_NAME": nameOfService}
}

// whileCodesLeave runs the worker, which sends the e-mails and the SMS.
func whileCodesLeave[Server interface {
	whileWorkerRuns(ctx context.Context, run func() error) error
}](run func(context.Context, Server) error) func(context.Context, Server) error {
	return func(ctx context.Context, server Server) error {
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

func (s authServer) signInWith(ctx context.Context, code receivedCode) api.Answer {
	return s.client.Post(ctx, otpSessions, code.body())
}

// resetPassword chooses `replacementPassword`.
func (s authServer) resetPassword(ctx context.Context, code receivedCode) api.Answer {
	return s.client.Post(ctx, resetPasswords, code.body(field("newPassword", replacementPassword)))
}

// resetForgottenPassword receives a code for the member, then uses it.
func (s authServer) resetForgottenPassword(ctx context.Context) error {
	code, err := s.receiveCode(ctx, forgotPasswords)
	if err != nil {
		return err
	}

	return s.resetPassword(ctx, code).Is(http.StatusNoContent)
}

func (s authServer) userWithPassword(email, password string) user {
	return user{client: s.client, email: email, password: password}
}

func isWrongCode(answer api.Answer) error {
	return answer.RefusesWith(http.StatusUnauthorized, "wrong_code")
}
