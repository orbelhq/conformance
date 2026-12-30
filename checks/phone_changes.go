package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/orbelhq/conformance/databases"
)

func phoneChanges() []Check {
	return []Check{
		{Says: "adds a phone to an account once the code that it received comes back",
			Rules: []string{"J33"}, Step: 11, Run: onSMSServer(addsAPhoneAfterItsCode)},
		{Says: "refuses the code of a new phone to somebody else, and for any other use",
			Rules: []string{"J24", "J33"}, Step: 11, Run: onSMSServer(tiesTheCodeOfAPhoneToItsUser)},
		{Says: "ends the sessions and the codes of a user whose phone changes, and tells the old phone",
			Rules: []string{"J32"}, Step: 11, Run: onSMSServer(endsAllAfterAPhoneChange)},
		{Says: "ends the code of an SMS when the password changes",
			Rules: []string{"J32"}, Step: 11, Run: onSMSServer(endsTheSMSWithThePassword)},
		{Says: "changes a phone up to 10 minutes after the sign in, and not later",
			Rules: []string{"J30"}, Step: 11, Run: onSMSWitness(onPostgreSQLProject(asksForARecentSignInBeforeAPhone))},
	}
}

func addsAPhoneAfterItsCode(ctx context.Context, server smsServer) error {
	member, code, err := server.receiveNewPhoneCode(ctx, server.member(), ivorianPhone)
	if err != nil {
		return err
	}

	err = errors.Join(
		isWrongCode(member.confirmPhone(ctx, code.wrong())),
		server.askForSMS(ctx, ivorianPhone).Is(http.StatusAccepted),
	)

	return errors.Join(
		err, server.sentExactly(ctx, 1, ivorianPhone),
		member.confirmPhone(ctx, code).Is(http.StatusNoContent),
		server.signsInWith(ctx, ivorianPhone),
	)
}

func (s smsServer) signsInWith(ctx context.Context, phone string) error {
	code, err := s.receiveSignInSMS(ctx, phone)
	if err != nil {
		return err
	}

	return s.signInWith(ctx, code).Is(http.StatusCreated)
}

func tiesTheCodeOfAPhoneToItsUser(ctx context.Context, server smsServer) error {
	teammate, _, err := server.createTeammate(ctx)
	teammate, sessionErr := teammate.openSession(ctx)
	addErr := server.givePhone(ctx, server.member(), ivorianPhone)
	toSignIn, codeErr := server.receiveSignInSMS(ctx, ivorianPhone)
	member, code, changeErr := server.receiveNewPhoneCode(ctx, server.member(), canadianPhone)

	if err = errors.Join(err, sessionErr, addErr, codeErr, changeErr); err != nil {
		return err
	}

	return errors.Join(
		isWrongCode(member.confirmPhone(ctx, toSignIn)),
		isWrongCode(member.confirmEmail(ctx, code)),
		isWrongCode(teammate.confirmPhone(ctx, code)),
		isWrongCode(server.signInWith(ctx, code)),
		isWrongCode(server.resetPassword(ctx, code)), isWrongCode(server.resetPassword(ctx, toSignIn)),
		server.signInWith(ctx, toSignIn).Is(http.StatusCreated),
		member.confirmPhone(ctx, code).Is(http.StatusNoContent),
	)
}

func endsAllAfterAPhoneChange(ctx context.Context, server smsServer) error {
	err := server.givePhone(ctx, server.member(), ivorianPhone)
	otherSession, sessionErr := server.member().openSession(ctx)
	old, oldErr := server.receiveSignInSMS(ctx, ivorianPhone)
	toReset, resetErr := server.receiveCode(ctx, forgotPasswords)
	member, code, codeErr := server.receiveNewPhoneCode(ctx, server.member(), canadianPhone)

	if err = errors.Join(err, sessionErr, oldErr, resetErr, codeErr); err != nil {
		return err
	}

	return errors.Join(
		member.confirmPhone(ctx, code).Is(http.StatusNoContent),
		member.isSignedOut(ctx), otherSession.isSignedOut(ctx),
		isWrongCode(server.signInWith(ctx, old)), isWrongCode(server.resetPassword(ctx, toReset)),
		server.signsInWith(ctx, canadianPhone),
		server.tellsTheOldPhone(ctx),
	)
}

// tellsTheOldPhone reads the last SMS of `ivorianPhone`, which opens the account no more.
func (s smsServer) tellsTheOldPhone(ctx context.Context) error {
	const (
		toAddThePhone   = 1
		toSignIn        = 1
		toTellTheChange = 1
	)

	err := errors.Join(
		s.askForSMS(ctx, ivorianPhone).Is(http.StatusAccepted),
		s.sentExactly(ctx, toAddThePhone+toSignIn+toTellTheChange, ivorianPhone),
	)
	if err != nil {
		return err
	}

	messages, err := s.smsTo(ivorianPhone)
	if codes := codesInText(messages[len(messages)-1].Text); len(codes) > 0 {
		err = fmt.Errorf("the old phone received the codes %q, and it does not belong to the account", codes)
	}

	return err
}

func endsTheSMSWithThePassword(ctx context.Context, server smsServer) error {
	err := server.givePhone(ctx, server.member(), ivorianPhone)
	code, codeErr := server.receiveSignInSMS(ctx, ivorianPhone)
	member, sessionErr := server.member().openSession(ctx)

	if err = errors.Join(err, codeErr, sessionErr); err != nil {
		return err
	}

	return errors.Join(
		member.chooseReplacementPassword(ctx).Is(http.StatusNoContent),
		isWrongCode(server.signInWith(ctx, code)), server.signsInWith(ctx, ivorianPhone),
	)
}

// asksForARecentSignInBeforeAPhone changes the phone 9 minutes after the sign in, then asks again after 10.
func asksForARecentSignInBeforeAPhone(ctx context.Context, own project, database *databases.Database) error {
	own.settings["ALPHA_SMS_URL"] = "http://127.0.0.1:9"

	if err := own.migrateWithOldSessionStore(ctx, database); err != nil {
		return err
	}

	return withSMSServer(nil, whileCodesLeave(func(ctx context.Context, server smsServer) error {
		member, code, err := server.receiveNewPhoneCode(ctx, server.member(), ivorianPhone)
		if err != nil {
			return err
		}

		nobody := user{client: server.client, token: "not-a-token"}
		err = errors.Join(
			nobody.askForNewPhone(ctx, canadianPhone).RefusesWith(http.StatusUnauthorized, "unauthenticated"),
			nobody.confirmPhone(ctx, code).RefusesWith(http.StatusUnauthorized, "unauthenticated"),
			server.age(ctx, database, sessionStarts, 9),
			member.askForNewPhone(ctx, canadianPhone).Is(http.StatusAccepted),
			member.confirmPhone(ctx, code).Is(http.StatusNoContent),
		)
		member, late, lateErr := server.receiveNewPhoneCode(ctx, server.member(), "+33612345678")

		return errors.Join(
			err, lateErr, server.age(ctx, database, sessionStarts, 10),
			needsARecentSignIn(member.askForNewPhone(ctx, canadianPhone)),
			needsARecentSignIn(member.confirmPhone(ctx, late)),
		)
	}))(ctx, own)
}
