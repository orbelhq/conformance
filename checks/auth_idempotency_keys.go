package checks

import (
	"context"
	"errors"
	"maps"
	"net/http"
)

func authIdempotencyKeys() []Check {
	return []Check{
		{Says: "refuses an Idempotency-Key to ask for a code or use it, and to change a password or an email",
			Rules: []string{"H10"}, Step: 11, Run: onAuthServer(keysInDatabase(), refusesIdempotencyKeys)},
	}
}

// refusesIdempotencyKeys sends requests that are right, but for their key, then shows that no
// e-mail left, and that the session and the other codes still work.
func refusesIdempotencyKeys(ctx context.Context, server authServer) error {
	toSignIn, signInErr := server.receiveCode(ctx, otps)
	toReset, resetErr := server.receiveCode(ctx, forgotPasswords)
	member, forNewEmail, err := server.receiveNewEmailCode(ctx)

	kept := withKey(newIdempotencyKey(), users, objectOf(field("email", invitedEmail)))
	if err = errors.Join(signInErr, resetErr, err, server.client.Send(ctx, kept).Is(http.StatusCreated)); err != nil {
		return err
	}

	sent := len(server.triesFor(memberEmail))
	askForCode := objectOf(field("email", memberEmail))

	err = member.cannotGiveAnIdempotencyKey(ctx, map[string]string{
		otps:                  askForCode,
		forgotPasswords:       askForCode,
		otpSessions:           toSignIn.body(),
		resetPasswords:        toReset.body(field("newPassword", replacementPassword)),
		packagePasswordChange: objectOf(field("newPassword", replacementPassword)),
		emailChange:           objectOf(field("email", unknownEmail)),
		emailConfirmation:     forNewEmail.body(),
	})

	return errors.Join(
		err, sleep(ctx, quietTime),
		checkCount("for the member", len(server.triesFor(memberEmail)), sent),
		checkCount("for the new email", len(server.triesFor(unknownEmail)), 0),
		server.signInWith(ctx, toSignIn).Is(http.StatusCreated),
		member.confirmEmail(ctx, forNewEmail).Is(http.StatusNoContent),
	)
}

// cannotGiveAnIdempotencyKey sends each body to its address, in the session of the user.
func (u user) cannotGiveAnIdempotencyKey(ctx context.Context, bodies map[string]string) error {
	var failures []error

	for path, body := range bodies {
		request := withKey(newIdempotencyKey(), path, body)
		maps.Copy(request.Headers, u.authorization())

		failures = append(failures, u.client.Send(ctx, request).RefusesWith(http.StatusBadRequest, "idempotency_not_enabled"))
	}

	return errors.Join(failures...)
}
