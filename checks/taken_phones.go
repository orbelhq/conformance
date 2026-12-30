package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
)

func takenPhones() []Check {
	return []Check{
		{Says: "refuses the phone of another user, and only when its code comes back",
			Rules: []string{"J26", "J33"}, Step: 11, Run: onSMSServer(refusesThePhoneOfAnother)},
		{Says: "refuses a phone that another user took before its code came back",
			Rules: []string{"J33"}, Step: 11, Run: onSMSServer(refusesAPhoneTakenMeanwhile)},
	}
}

func refusesThePhoneOfAnother(ctx context.Context, server smsServer) error {
	teammate, _, err := server.createTeammate(ctx)
	addErr := server.givePhone(ctx, teammate, ivorianPhone)
	member, code, codeErr := server.receiveNewPhoneCode(ctx, server.member(), ivorianPhone)

	if err = errors.Join(err, addErr, codeErr); err != nil {
		return err
	}

	err = member.confirmPhone(ctx, code).RefusesWith(http.StatusConflict, "phone_taken")
	toSignIn, signInErr := server.receiveSignInSMS(ctx, ivorianPhone)

	if err = errors.Join(err, signInErr); err != nil {
		return err
	}

	return errors.Join(
		server.signInWith(ctx, toSignIn).Is(http.StatusCreated), teammate.hasASessionBySMS(ctx),
	)
}

func (u user) hasASessionBySMS(ctx context.Context) error {
	opened, err := u.openSession(ctx)
	listed, listErr := opened.listSessions(ctx)

	if err = errors.Join(err, listErr); err != nil {
		return err
	}

	if !slices.ContainsFunc(listed, func(one sessionView) bool { return one.Method == "sms_otp" }) {
		err = fmt.Errorf("the code opened no session of %s: %+v", u.email, listed)
	}

	return err
}

func refusesAPhoneTakenMeanwhile(ctx context.Context, server smsServer) error {
	teammate, _, err := server.createTeammate(ctx)
	member, code, codeErr := server.receiveNewPhoneCode(ctx, server.member(), ivorianPhone)

	if err = errors.Join(err, codeErr, server.givePhone(ctx, teammate, ivorianPhone)); err != nil {
		return err
	}

	return errors.Join(
		member.confirmPhone(ctx, code).RefusesWith(http.StatusConflict, "phone_taken"),
		server.signsInWith(ctx, ivorianPhone), teammate.hasASessionBySMS(ctx),
	)
}
