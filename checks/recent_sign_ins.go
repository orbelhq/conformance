package checks

import (
	"context"
	"errors"
	"maps"
	"net/http"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/program"
)

func recentSignIns() []Check {
	return []Check{
		{Says: "changes a password or an email up to 10 minutes after the sign in, and not later",
			Rules: []string{"J30"}, Step: 11, Run: onAuthWitness(onPostgreSQLProject(asksForARecentSignIn))},
		{Says: "changes a password or an email for nobody who is not signed in",
			Rules: []string{"J30"}, Step: 11, Run: onAuthServer(nil, changesNothingForAStranger)},
	}
}

const thirdEmail = "third.address@example.com"

func asksForARecentSignIn(ctx context.Context, own project, database *databases.Database) error {
	if err := own.migrateWithOldSessionStore(ctx, database); err != nil {
		return err
	}

	return withAuthServer(nil, whileCodesLeave(func(ctx context.Context, server authServer) error {
		member, err := server.changesAllAtNineMinutes(ctx, database)
		if err != nil {
			return err
		}

		code, err := server.receiveCodeAt(ctx, thirdEmail, func() api.Answer {
			return member.askForNewEmail(ctx, thirdEmail)
		})
		if err = errors.Join(err, server.age(ctx, database, sessionStarts, 1)); err != nil {
			return err
		}

		return errors.Join(checkEach(member.accountChanges(ctx, code), needsARecentSignIn), member.isSignedIn(ctx))
	}))(ctx, own)
}

// migrateWithOldSessionStore gives the settings that the package auth and its emails need, even to migrate.
func (p project) migrateWithOldSessionStore(ctx context.Context, database *databases.Database) error {
	maps.Copy(p.settings, emailSettings(smtpsScheme, "127.0.0.1:9"))
	maps.Copy(p.settings, authSettings())

	return p.ageSessionStore(ctx, database)
}

// changesAllAtNineMinutes signs in again after each change, which ends the sessions. The last one is 9 minutes old too.
func (s authServer) changesAllAtNineMinutes(ctx context.Context, database *databases.Database) (user, error) {
	member, code, err := s.receiveNewEmailCode(ctx)
	if err != nil {
		return member, err
	}

	err = errors.Join(
		s.age(ctx, database, sessionStarts, 9), member.confirmEmail(ctx, code).Is(http.StatusNoContent),
	)

	member, moveErr := s.userWithPassword(newEmail, program.UserPassword).openSession(ctx)
	if err = errors.Join(err, moveErr); err != nil {
		return member, err
	}

	err = errors.Join(
		s.age(ctx, database, sessionStarts, 9), member.chooseReplacementPassword(ctx).Is(http.StatusNoContent),
	)
	member, signInErr := s.userWithPassword(newEmail, replacementPassword).openSession(ctx)

	return member, errors.Join(err, signInErr, s.age(ctx, database, sessionStarts, 9))
}

func needsARecentSignIn(answer api.Answer) error {
	return answer.RefusesWith(http.StatusForbidden, "recent_login_required")
}

func changesNothingForAStranger(ctx context.Context, server authServer) error {
	member, code, err := server.receiveNewEmailCode(ctx)
	if err != nil {
		return err
	}

	nobody := user{client: server.client, token: "not-a-token"}

	return errors.Join(checkEach(nobody.accountChanges(ctx, code), func(answer api.Answer) error {
		return answer.RefusesWith(http.StatusUnauthorized, "unauthenticated")
	}), member.confirmEmail(ctx, code).Is(http.StatusNoContent))
}

// accountChanges asks for each change that needs a recent sign in. No check expects one to succeed.
func (u user) accountChanges(ctx context.Context, code receivedCode) map[string]api.Answer {
	return map[string]api.Answer{
		"the password":                 u.chooseReplacementPassword(ctx),
		"the email":                    u.askForNewEmail(ctx, thirdEmail),
		"the confirmation of an email": u.confirmEmail(ctx, code),
	}
}
