package checks

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

// packagePasswordChange is the address of the package `auth`. The one of the witness `accounts` is passwordChanges.
const packagePasswordChange = "/v1/password/change"

func passwordResets() []Check {
	return slices.Concat(
		[]Check{
			{Says: "lets an invited user choose a first password with a code",
				Rules: []string{"J33"}, Step: 11, Run: onAuthServer(nil, choosesAFirstPassword)},
			{Says: "refuses a weak password, by a code or in a session",
				Rules: []string{"J4"}, Step: 11, Run: onAuthServer(nil, refusesAWeakNewPassword)},
			{Says: "refuses an Idempotency-Key to sign in with a code, even when the project keeps the keys",
				Rules: []string{"H10"}, Step: 11, Run: onAuthServer(keysInDatabase(), refusesTheKeyOfASignInWithACode)},
		},
		onEachDatabaseWithAuth(
			Check{Says: "ends the sessions and the codes of a user who chooses a new password with a code",
				Rules: []string{"J32"}, Step: 11},
			endsAllAfterAReset,
		),
		onEachDatabaseWithAuth(
			Check{Says: "ends the sessions and the codes of a user who changes the password in a session",
				Rules: []string{"J32"}, Step: 11},
			endsAllAfterAPasswordChange,
		),
	)
}

func (s authServer) member() user {
	return s.userWithPassword(memberEmail, program.UserPassword)
}

func (u user) chooseReplacementPassword(ctx context.Context) api.Answer {
	return u.send(ctx, http.MethodPost, packagePasswordChange, objectOf(field("newPassword", replacementPassword)))
}

func choosesAFirstPassword(ctx context.Context, server authServer) error {
	invited := server.userWithPassword(invitedEmail, replacementPassword)

	if err := server.createUser(ctx, field("email", invitedEmail)); err != nil {
		return err
	}

	code, err := server.receiveCodeAt(ctx, invitedEmail, func() api.Answer {
		return server.askForCode(ctx, forgotPasswords, invitedEmail)
	})
	if err != nil {
		return err
	}

	return errors.Join(
		invited.cannotSignIn(ctx),
		server.resetPassword(ctx, code).Is(http.StatusNoContent),
		invited.signIn(ctx).Is(http.StatusCreated),
	)
}

// refusesAWeakNewPassword tries a password that is too short, then a common one of 12 characters.
func refusesAWeakNewPassword(ctx context.Context, server authServer) error {
	member, err := server.member().openSession(ctx)
	code, codeErr := server.receiveCode(ctx, forgotPasswords)

	if err = errors.Join(err, codeErr); err != nil {
		return err
	}

	answers := map[string]api.Answer{}
	for _, weak := range []string{"eleven char", "qwerty123456"} {
		chosen := field("newPassword", weak)
		answers[weak+" by a code"] = server.client.Post(ctx, resetPasswords, code.body(chosen))
		answers[weak+" in a session"] = member.send(ctx, http.MethodPost, packagePasswordChange, objectOf(chosen))
	}

	return errors.Join(checkEach(answers, func(answer api.Answer) error {
		return answer.RefusesWith(http.StatusUnprocessableEntity, "weak_password")
	}), member.isSignedIn(ctx), server.member().signIn(ctx).Is(http.StatusCreated))
}

func endsAllAfterAReset(ctx context.Context, server authServer) error {
	return server.endsAll(ctx, func(user) error {
		code, err := server.receiveCode(ctx, forgotPasswords)
		if err != nil {
			return err
		}

		return server.resetPassword(ctx, code).Is(http.StatusNoContent)
	})
}

func endsAllAfterAPasswordChange(ctx context.Context, server authServer) error {
	return server.endsAll(ctx, func(member user) error {
		return member.chooseReplacementPassword(ctx).Is(http.StatusNoContent)
	})
}

// endsAll opens two sessions, asks for two codes, and chooses `replacementPassword`. Only it works afterwards.
func (s authServer) endsAll(ctx context.Context, choose func(user) error) error {
	member, forNewEmail, err := s.receiveNewEmailCode(ctx)
	otherSession, sessionErr := member.openSession(ctx)
	toSignIn, codeErr := s.receiveCode(ctx, otps)

	if err = errors.Join(err, sessionErr, codeErr); err != nil {
		return err
	}

	if err = choose(member); err != nil {
		return err
	}

	again, err := s.userWithPassword(memberEmail, replacementPassword).openSession(ctx)

	return errors.Join(
		err, member.isSignedOut(ctx), otherSession.isSignedOut(ctx), member.cannotSignIn(ctx),
		isWrongCode(s.signInWith(ctx, toSignIn)),
		isWrongCode(again.confirmEmail(ctx, forNewEmail)),
	)
}

// refusesTheKeyOfASignInWithACode creates a user with a key first: the project keeps the keys.
func refusesTheKeyOfASignInWithACode(ctx context.Context, server authServer) error {
	code, err := server.receiveCode(ctx, otps)
	if err != nil {
		return err
	}

	kept := withKey(newIdempotencyKey(), users, objectOf(field("email", invitedEmail)))
	refused := withKey(newIdempotencyKey(), otpSessions, code.body())

	return errors.Join(
		server.client.Send(ctx, kept).Is(http.StatusCreated),
		server.client.Send(ctx, refused).RefusesWith(http.StatusBadRequest, "idempotency_not_enabled"),
		server.signInWith(ctx, code).Is(http.StatusCreated),
	)
}
