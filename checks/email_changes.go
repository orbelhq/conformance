package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

const (
	emailChange       = "/v1/email/change"
	emailConfirmation = "/v1/email/confirm"

	newEmail = "new.address@example.com"
)

func emailChanges() []Check {
	return slices.Concat(
		[]Check{
			{Says: "keeps the old email until the code that the new one received comes back",
				Rules: []string{"J33"}, Step: 11, Run: onAuthServer(nil, keepsTheEmailUntilItsCode)},
			{Says: "tells the old email that it was replaced",
				Rules: []string{"J32"}, Step: 11, Run: onAuthServer(nil, tellsTheOldEmail)},
			{Says: "refuses the code of a new email to somebody else, and to sign in",
				Rules: []string{"J24", "J33"}, Step: 11, Run: onAuthServer(nil, tiesTheCodeOfAnEmailToItsUser)},
			{Says: "refuses the email of another user",
				Rules: []string{"J33"}, Step: 11, Run: onAuthServer(nil, refusesTheEmailOfAnother)},
			{Says: "refuses an email that another user took before its code came back",
				Rules: []string{"J33"}, Step: 11, Run: onAuthServer(nil, refusesAnEmailTakenMeanwhile)},
		},
		onEachDatabaseWithAuth(
			Check{Says: "ends the sessions and the codes of a user whose email changes", Rules: []string{"J32"}, Step: 11},
			endsAllAfterAnEmailChange,
		),
	)
}

func (u user) askForNewEmail(ctx context.Context, email string) api.Answer {
	return u.send(ctx, http.MethodPost, emailChange, objectOf(field("email", email)))
}

func (u user) confirmEmail(ctx context.Context, code emailedCode) api.Answer {
	return u.send(ctx, http.MethodPost, emailConfirmation, code.body())
}

// receiveNewEmailCode gives `memberEmail` in a session, and the code that `newEmail` received.
func (s authServer) receiveNewEmailCode(ctx context.Context) (user, emailedCode, error) {
	member, err := s.member().openSession(ctx)
	if err != nil {
		return member, emailedCode{}, err
	}

	code, err := s.receiveCodeAt(ctx, newEmail, func() api.Answer { return member.askForNewEmail(ctx, newEmail) })

	return member, code, err
}

func keepsTheEmailUntilItsCode(ctx context.Context, server authServer) error {
	member, code, err := server.receiveNewEmailCode(ctx)
	if err != nil {
		return err
	}

	moved := server.userWithPassword(newEmail, program.UserPassword)

	return errors.Join(
		moved.cannotSignIn(ctx),
		isWrongCode(member.confirmEmail(ctx, code.wrong())),
		moved.cannotSignIn(ctx),
		server.member().signIn(ctx).Is(http.StatusCreated),
		member.confirmEmail(ctx, code).Is(http.StatusNoContent),
		moved.signIn(ctx).Is(http.StatusCreated),
		member.cannotSignIn(ctx),
	)
}

func tellsTheOldEmail(ctx context.Context, server authServer) error {
	member, code, err := server.receiveNewEmailCode(ctx)
	if err = errors.Join(err, checkCount("before the change", len(server.triesFor(memberEmail)), 0)); err != nil {
		return err
	}

	err = member.confirmEmail(ctx, code).Is(http.StatusNoContent)
	tries, triesErr := server.waitForTries(ctx, 1, memberEmail)

	if err = errors.Join(err, triesErr); err != nil {
		return err
	}

	codes, err := codesIn(tries[0])
	if len(codes) > 0 {
		err = fmt.Errorf("the old email received the codes %q, and it does not belong to the account", codes)
	}

	return err
}

func tiesTheCodeOfAnEmailToItsUser(ctx context.Context, server authServer) error {
	createErr := server.createUser(ctx, field("email", teammateEmail), field("password", program.UserPassword))
	teammate, teammateErr := server.userWithPassword(teammateEmail, program.UserPassword).openSession(ctx)
	member, err := server.member().openSession(ctx)
	toSignIn, codeErr := server.receiveCode(ctx, otps)

	if err = errors.Join(createErr, teammateErr, err, codeErr); err != nil {
		return err
	}

	refusal := isWrongCode(member.confirmEmail(ctx, toSignIn))
	opened := server.signInWith(ctx, toSignIn).Is(http.StatusCreated)

	member, code, err := server.receiveNewEmailCode(ctx)
	if err = errors.Join(refusal, opened, err); err != nil {
		return err
	}

	return errors.Join(
		isWrongCode(teammate.confirmEmail(ctx, code)),
		isWrongCode(server.signInWith(ctx, code)),
		member.confirmEmail(ctx, code).Is(http.StatusNoContent),
	)
}

// refusesTheEmailOfAnother accepts the refusal at the request, or with the right code: no rule says when it comes.
func refusesTheEmailOfAnother(ctx context.Context, server authServer) error {
	createErr := server.createUser(ctx, field("email", teammateEmail), field("password", replacementPassword))
	member, err := server.member().openSession(ctx)

	if err = errors.Join(createErr, err); err != nil {
		return err
	}

	var refusal api.Answer

	code, err := server.receiveCodeAt(ctx, teammateEmail, func() api.Answer {
		refusal = member.askForNewEmail(ctx, teammateEmail)

		return refusal
	})
	if refusal.Is(http.StatusAccepted) == nil {
		if err != nil {
			return err
		}

		refusal = member.confirmEmail(ctx, code)
	}

	return errors.Join(
		refusal.RefusesWith(http.StatusConflict, "email_taken"),
		member.signIn(ctx).Is(http.StatusCreated),
		server.userWithPassword(teammateEmail, replacementPassword).signIn(ctx).Is(http.StatusCreated),
	)
}

func refusesAnEmailTakenMeanwhile(ctx context.Context, server authServer) error {
	member, code, err := server.receiveNewEmailCode(ctx)
	createErr := server.createUser(ctx, field("email", newEmail), field("password", replacementPassword))

	if err = errors.Join(err, createErr); err != nil {
		return err
	}

	return errors.Join(
		member.confirmEmail(ctx, code).RefusesWith(http.StatusConflict, "email_taken"),
		member.signIn(ctx).Is(http.StatusCreated),
		server.userWithPassword(newEmail, replacementPassword).signIn(ctx).Is(http.StatusCreated),
	)
}

func endsAllAfterAnEmailChange(ctx context.Context, server authServer) error {
	otherSession, sessionErr := server.member().openSession(ctx)
	toReset, resetErr := server.receiveCode(ctx, forgotPasswords)
	member, code, err := server.receiveNewEmailCode(ctx)

	if err = errors.Join(sessionErr, resetErr, err); err != nil {
		return err
	}

	return errors.Join(
		member.confirmEmail(ctx, code).Is(http.StatusNoContent),
		member.isSignedOut(ctx), otherSession.isSignedOut(ctx),
		isWrongCode(server.resetPassword(ctx, toReset)),
		server.userWithPassword(newEmail, program.UserPassword).signIn(ctx).Is(http.StatusCreated),
	)
}
