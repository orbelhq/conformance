package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/program"
)

// erasedUsers checks what the package forgets when the project erases somebody.
func (s *sharedProviders) erasedUsers() []Check {
	return slices.Concat(
		s.onEachDatabase(
			Check{Says: "forgets the linked accounts of a user whom the project erases, and none when the project refuses",
				Rules: []string{"J52"}, Step: 11},
			forgetsLinksWithTheUser,
		),
		[]Check{
			{Says: "keeps no phone, code, passkey, PIN or linked account of an erased user",
				Rules: []string{"J52"}, Step: 11, Run: onWitnessIn("auth/google-and-devices",
					onPostgreSQLProject(s.forgetsDevices))},
			{Says: "keeps no app, recovery code or waiting sign in of an erased user",
				Rules: []string{"J52"}, Step: 11, Run: onWitnessIn("auth/google-with-mfa",
					onPostgreSQLProject(s.forgetsApps))},
		},
	)
}

// identifiedUser is a user that the project can suspend or erase.
type identifiedUser struct {
	user

	id string
}

// addIdentifiedUser creates one more user, and opens a session of this user.
func (s authServer) addIdentifiedUser(ctx context.Context, email string) (identifiedUser, error) {
	id, err := s.createIdentifiedUser(ctx, field("email", email), field("password", program.UserPassword))
	opened, signInErr := s.userWithPassword(email, program.UserPassword).openSession(ctx)

	return identifiedUser{opened, id}, errors.Join(err, signInErr)
}

// askTo asks the project to do something with a user.
func (u user) askTo(ctx context.Context, action, userID, body string) api.Answer {
	return u.send(ctx, http.MethodPost, users+"/"+userID+"/"+action, body)
}

func (u identifiedUser) erase(ctx context.Context) api.Answer {
	return u.askTo(ctx, "erase", u.id, "{}")
}

// isNotErased asks for an erasure that the project refuses, once the package removed all.
func (u identifiedUser) isNotErased(ctx context.Context) error {
	answer := u.askTo(ctx, "erase", u.id, `{"isRefused":true}`)

	return errors.Join(answer.RefusesWith(http.StatusConflict, "erasure_refused"), u.isSignedIn(ctx))
}

func forgetsLinksWithTheUser(ctx context.Context, server serverWithProviders) error {
	google, apple := server.onGoogle("ada"), server.onApple("ada")

	teammate, err := server.addIdentifiedUser(ctx, teammateEmail)
	member, memberErr := server.member().openSession(ctx)

	if err = errors.Join(
		err, memberErr, server.link(ctx, teammate.user, google).Is(http.StatusCreated),
		server.link(ctx, teammate.user, apple).Is(http.StatusCreated),
		server.link(ctx, member, server.onGoogle("grace")).Is(http.StatusCreated),
		teammate.isNotErased(ctx),
		teammate.hasLinks(ctx, "apple", "google"), teammate.erase(ctx).Is(http.StatusNoContent),
		teammate.isSignedOut(ctx), teammate.cannotSignIn(ctx), member.hasLinks(ctx, "google"),
	); err != nil {
		return err
	}

	return errors.Join(server.opensANewAccount(ctx, google), server.opensANewAccount(ctx, apple))
}

// opensANewAccount signs in with an account of Google or Apple that opens nothing any more.
func (s serverWithProviders) opensANewAccount(ctx context.Context, who identity) error {
	newcomer, err := s.openSessionAs(ctx, who)

	return errors.Join(err, newcomer.hasSessions(ctx, 1))
}

// forgetsDevices erases the only user who ever signed in: nothing remains in these tables.
func (s *sharedProviders) forgetsDevices(ctx context.Context, own project, database *databases.Database) error {
	return s.withDeviceServer(func(ctx context.Context, server deviceServer) error {
		google := server.onGoogle("ada")
		teammate, err := server.addIdentifiedUser(ctx, teammateEmail)

		if err = errors.Join(
			err, server.link(ctx, teammate.user, google).Is(http.StatusCreated), server.addPhone(ctx, teammate.user),
		); err != nil {
			return err
		}

		if teammate.user, err = server.openSessionAs(ctx, google); err != nil {
			return err
		}

		_, err = teammate.addPasskey(ctx)
		_, requestErr := teammate.requestNewPasskey(ctx)
		tables := []string{"user_phones", "otps", "passkeys", "passkey_challenges", "pins", "account_links"}

		return errors.Join(
			err, requestErr, teammate.choosePIN(ctx, memberPIN).Is(http.StatusCreated),
			smsServer{server.authServer, server.company}.askForSMS(ctx, ivorianPhone).Is(http.StatusAccepted),
			haveRows(ctx, database, tables...), teammate.erase(ctx).Is(http.StatusNoContent),
			areEmpty(ctx, database, tables...),
		)
	})(ctx, own)
}

// forgetsApps leaves a sign in that waits for its second proof.
func (s *sharedProviders) forgetsApps(ctx context.Context, own project, database *databases.Database) error {
	return s.withServer(func(ctx context.Context, server serverWithProviders) error {
		teammate, id, err := server.createTeammate(ctx)
		added, addErr := server.addFirstApp(ctx, teammate)
		waiting, signInErr := readWaitingSignIn(teammate.signIn(ctx), "totp")

		if err = errors.Join(err, addErr, signInErr); err != nil {
			return err
		}

		tables := []string{"authenticators", "recovery_codes", "pending_sign_ins", "mfa_enrollments"}

		return errors.Join(
			haveRows(ctx, database, tables...),
			identifiedUser{added.user, id}.erase(ctx).Is(http.StatusNoContent),
			areEmpty(ctx, database, tables...),
			signInHasExpired(server.giveSecondProof(ctx, waiting, added.app.RecoveryCodes[0])),
		)
	})(ctx, own)
}

func haveRows(ctx context.Context, database *databases.Database, tables ...string) error {
	return countRows(ctx, database, tables, func(rows string) bool { return rows != "0" })
}

func areEmpty(ctx context.Context, database *databases.Database, tables ...string) error {
	return countRows(ctx, database, tables, func(rows string) bool { return rows == "0" })
}

// countRows reads tables that the rules name.
func countRows(
	ctx context.Context, database *databases.Database, tables []string, isRight func(rows string) bool,
) error {
	var failures []error

	for _, table := range tables {
		rows, err := database.Run(ctx, "SELECT COUNT(*) FROM "+table)
		if err == nil && !isRight(rows) {
			err = fmt.Errorf("the table %s holds %s rows", table, rows)
		}

		failures = append(failures, err)
	}

	return errors.Join(failures...)
}
