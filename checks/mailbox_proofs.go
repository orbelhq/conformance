package checks

import (
	"context"
	"errors"
	"net/http"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

const lastPassword = "eleven grey hills of the user"

func mailboxProofs() []Check {
	return []Check{
		{Says: "adds no first app for a user whose proofs all come from the mailbox, unless the team gave a code",
			Rules: []string{"J43"}, Step: 11, Run: addsNoAppWithTheMailboxAlone},
	}
}

func addsNoAppWithTheMailboxAlone(ctx context.Context, witness Witness) error {
	var teammateID string

	return whenMFAComes(func(ctx context.Context, server authServer) error {
		id, err := server.createUserWhoSignedIn(ctx, teammateEmail)
		teammateID = id
		_, memberErr := server.createUserWhoSignedIn(ctx, memberEmail)

		return errors.Join(
			err, memberErr, server.changePasswordWithACode(ctx, teammateEmail),
			server.createUserWithEmailedPassword(ctx, invitedEmail),
			server.createUserWithEmailedPassword(ctx, newEmail), server.changeEmailedPassword(ctx, newEmail),
		)
	}, func(ctx context.Context, server authServer) error {
		code, err := server.receiveCode(ctx, otps)
		if err != nil {
			return err
		}

		teammate := server.userWithPassword(teammateEmail, lastPassword)
		err = checkEach(map[string]api.Answer{
			"a code by e-mail":                     server.signInWith(ctx, code),
			"a password changed after such a code": teammate.signIn(ctx),
			"a password chosen by e-mail":          server.userWithPassword(invitedEmail, replacementPassword).signIn(ctx),
			"such a password, then another one":    server.userWithPassword(newEmail, lastPassword).signIn(ctx),
		}, func(signedIn api.Answer) error { return server.refusesAnApp(ctx, signedIn) })
		teamCode, resetErr := server.resetMFA(ctx, teammateID)
		_, addErr := server.addFirstApp(ctx, teammate, teamCode)

		return errors.Join(err, resetErr, addErr)
	})(ctx, witness)
}

func (s authServer) refusesAnApp(ctx context.Context, signedIn api.Answer) error {
	waiting, err := readWaitingSignIn(signedIn, "totp_enrollment")
	if err != nil {
		return err
	}

	return s.addApp(ctx, waiting).RefusesWith(http.StatusForbidden, "mfa_enrollment_refused")
}

// createUserWhoSignedIn creates a user, whose account serves with its password.
func (s authServer) createUserWhoSignedIn(ctx context.Context, email string) (string, error) {
	id, err := s.createIdentifiedUser(ctx, field("email", email), field("password", program.UserPassword))

	return id, errors.Join(err, s.userWithPassword(email, program.UserPassword).signIn(ctx).Is(http.StatusCreated))
}

// createUserWithEmailedPassword gives `replacementPassword` to an account that already served.
func (s authServer) createUserWithEmailedPassword(ctx context.Context, email string) error {
	_, err := s.createUserWhoSignedIn(ctx, email)
	_, passwordErr := s.choosePasswordByEmail(ctx, email)

	return errors.Join(err, passwordErr)
}

// receiveCodeOfSignIn asks for the code that signs in the user with this email.
func (s authServer) receiveCodeOfSignIn(ctx context.Context, email string) (receivedCode, error) {
	return s.receiveCodeAt(ctx, email, func() api.Answer { return s.askForCode(ctx, otps, email) })
}

// changePasswordWithACode chooses `lastPassword` in a session that a code by e-mail opened.
func (s authServer) changePasswordWithACode(ctx context.Context, email string) error {
	code, err := s.receiveCodeOfSignIn(ctx, email)
	if err != nil {
		return err
	}

	opened, err := s.userWithPassword(email, "").withTokenOf(s.signInWith(ctx, code))

	return errors.Join(err, opened.choosePassword(ctx, lastPassword).Is(http.StatusNoContent))
}

// changeEmailedPassword chooses `lastPassword` in a session that `replacementPassword` opened.
func (s authServer) changeEmailedPassword(ctx context.Context, email string) error {
	opened, err := s.userWithPassword(email, replacementPassword).openSession(ctx)

	return errors.Join(err, opened.choosePassword(ctx, lastPassword).Is(http.StatusNoContent))
}
