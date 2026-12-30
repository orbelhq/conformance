package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

// newAccounts gives the checks of a project where the first right code creates an account.
func newAccounts() []Check {
	together := Check{
		Says:  "creates one account when two right codes of the same email, or of the same phone, arrive together",
		Rules: []string{"J24", "J33"}, Step: 11,
	}

	return append([]Check{
		{Says: "creates an account with the first right code of an email, and signs in to it with the next one",
			Rules: []string{"J24", "J33", "J64"}, Step: 11, Run: onNewAccounts(createsAnAccountByEmail)},
		{Says: "creates an account with the first right code of a phone, and signs in to it with the next one",
			Rules: []string{"J24", "J33", "J64"}, Step: 11, Run: onNewAccounts(createsAnAccountBySMS)},
		{Says: "creates no second account for an email or a phone that has one",
			Rules: []string{"J33"}, Step: 11, Run: onNewAccounts(keepsTheAccountsThatExist)},
		{Says: "creates no account when a code is asked, nor with a wrong code",
			Rules: []string{"J33"}, Step: 11, Run: onNewAccounts(createsNoAccountBeforeTheRightCode)},
		{Says: "creates no account for a forgotten password",
			Rules: []string{"J24", "J26"}, Step: 11, Run: onNewAccounts(createsNoAccountForAForgottenPassword)},
		{Says: "counts the codes by SMS that create an account in the number of the day",
			Rules: []string{"J28"}, Step: 11, Run: onNewAccounts(limitsTheSMSOfNewAccounts)},
	}, eachOn(onNewAccountsWitness, onEachDatabase(
		together, withSMSServer(nil, whileCodesLeave(createsOneAccountForTwoCodes)),
	))...)
}

func onNewAccountsWitness(run func(context.Context, Witness) error) func(context.Context, Witness) error {
	return onWitnessIn("auth/new-accounts", run)
}

func onNewAccounts(run func(context.Context, smsServer) error) func(context.Context, Witness) error {
	return onNewAccountsWitness(onSQLiteProject(withSMSServer(
		program.Settings{"OTPS_PER_IP": "100"}, whileCodesLeave(run),
	)))
}

func createsAnAccountByEmail(ctx context.Context, server smsServer) error {
	created, err := server.createsAnAccount(ctx, "email_otp", func() (receivedCode, error) {
		return server.receiveCodeOfSignIn(ctx, unknownEmail)
	})
	if err != nil {
		return err
	}

	// The project received the email: a password can be chosen with it.
	owner, err := server.choosePasswordByEmail(ctx, unknownEmail)
	if err != nil {
		return err
	}

	_, err = owner.openSession(ctx)

	return errors.Join(err, created.isSignedOut(ctx))
}

func createsAnAccountBySMS(ctx context.Context, server smsServer) error {
	created, err := server.createsAnAccount(ctx, "sms_otp", func() (receivedCode, error) {
		return server.receiveSignInSMS(ctx, ivorianPhone)
	})
	if err != nil {
		return err
	}

	// This account has no email yet.
	code, err := server.receiveCodeAt(ctx, newEmail, func() api.Answer { return created.askForNewEmail(ctx, newEmail) })
	if err = errors.Join(err, created.confirmEmail(ctx, code).Is(http.StatusNoContent)); err != nil {
		return err
	}

	byEmail, emailErr := server.receiveCodeOfSignIn(ctx, newEmail)
	bySMS, smsErr := server.receiveSignInSMS(ctx, ivorianPhone)

	return errors.Join(emailErr, smsErr, server.signInToOneAccount(ctx, byEmail, bySMS))
}

// createsAnAccount asks for two codes before the account exists. It gives the user of the first one, in a session.
func (s smsServer) createsAnAccount(
	ctx context.Context, method string, receive func() (receivedCode, error),
) (user, error) {
	first, err := receive()
	second, secondErr := receive()

	if err = errors.Join(err, secondErr, isWrongCode(s.signInWith(ctx, first.wrong()))); err != nil {
		return user{}, err
	}

	created, err := user{client: s.client}.withTokenOf(s.signInWith(ctx, first))
	if err != nil {
		return created, err
	}

	third, err := receive()

	return created, errors.Join(
		created.hasSessions(ctx, 1), created.isSignedInBy(ctx, method), isWrongCode(s.signInWith(ctx, first)),
		err, s.signInToOneAccount(ctx, second, third), created.hasSessions(ctx, 3),
	)
}

// signInToOneAccount opens a session with each code, and checks that they see the same number of sessions.
func (s authServer) signInToOneAccount(ctx context.Context, first, second receivedCode) error {
	one, err := user{client: s.client}.withTokenOf(s.signInWith(ctx, first))
	other, otherErr := user{client: s.client}.withTokenOf(s.signInWith(ctx, second))

	if err = errors.Join(err, otherErr); err != nil {
		return err
	}

	listed, err := one.listSessions(ctx)

	return errors.Join(err, other.hasSessions(ctx, len(listed)), one.hasSessions(ctx, max(2, len(listed))))
}

func (u user) hasSessions(ctx context.Context, expected int) error {
	listed, err := u.listSessions(ctx)
	if err == nil && len(listed) != expected {
		err = fmt.Errorf("the user has %d sessions, expected %d: %+v", len(listed), expected, listed)
	}

	return err
}

func keepsTheAccountsThatExist(ctx context.Context, server smsServer) error {
	err := server.givePhone(ctx, server.member(), ivorianPhone)
	member, sessionErr := server.member().openSession(ctx)
	byEmail, emailErr := server.receiveCode(ctx, otps)
	bySMS, smsErr := server.receiveSignInSMS(ctx, ivorianPhone)

	if err = errors.Join(err, sessionErr, emailErr, smsErr); err != nil {
		return err
	}

	return errors.Join(server.signInToOneAccount(ctx, byEmail, bySMS), member.hasSessions(ctx, 3))
}

// createsNoAccountBeforeTheRightCode ends by giving the email and the phone to users: nobody has them before.
func createsNoAccountBeforeTheRightCode(ctx context.Context, server smsServer) error {
	byEmail, err := server.receiveCodeOfSignIn(ctx, unknownEmail)
	bySMS, smsErr := server.receiveSignInSMS(ctx, ivorianPhone)

	if err = errors.Join(err, smsErr); err != nil {
		return err
	}

	return errors.Join(
		isWrongCode(server.signInWith(ctx, byEmail.wrong())), isWrongCode(server.signInWith(ctx, bySMS.wrong())),
		server.createUser(ctx, field("email", unknownEmail)), server.givePhone(ctx, server.member(), ivorianPhone),
	)
}

func createsNoAccountForAForgottenPassword(ctx context.Context, server smsServer) error {
	var request codeRequest

	err := server.askForCode(ctx, forgotPasswords, unknownEmail).Read(http.StatusAccepted, &request)
	known, codeErr := server.receiveCode(ctx, forgotPasswords)

	if err = errors.Join(err, codeErr); err != nil {
		return err
	}

	return errors.Join(
		isWrongCode(server.resetPassword(ctx, receivedCode{request.ID, known.digits})),
		server.serverWithMail.sentExactly(ctx, 0, unknownEmail),
		server.createUser(ctx, field("email", unknownEmail)),
	)
}

func limitsTheSMSOfNewAccounts(ctx context.Context, server smsServer) error {
	var err error
	for number := range smsPerDay {
		err = errors.Join(err, server.askForSMS(ctx, newCanadianPhone(number)).Is(http.StatusAccepted))
	}

	return errors.Join(
		err, isRateLimited(server.askForSMS(ctx, newCanadianPhone(smsPerDay))), server.sentInAll(ctx, smsPerDay),
	)
}

func createsOneAccountForTwoCodes(ctx context.Context, server smsServer) error {
	return checkEach(map[string]func() (receivedCode, error){
		"an email": func() (receivedCode, error) { return server.receiveCodeOfSignIn(ctx, unknownEmail) },
		"a phone":  func() (receivedCode, error) { return server.receiveSignInSMS(ctx, ivorianPhone) },
	}, func(receive func() (receivedCode, error)) error {
		return server.createsOneAccountAtOnce(ctx, receive)
	})
}

// createsOneAccountAtOnce lets the core answer 503 to one of the two codes: its database can be busy.
func (s authServer) createsOneAccountAtOnce(ctx context.Context, receive func() (receivedCode, error)) error {
	codes := make(chan receivedCode, 2)

	for range cap(codes) {
		code, err := receive()
		if err != nil {
			return err
		}

		codes <- code
	}

	answers := atOnce(cap(codes), func() api.Answer { return s.signInWith(ctx, <-codes) })

	opened, err := countOf(answers, http.StatusCreated, http.StatusServiceUnavailable)
	if err != nil {
		return err
	}

	if opened == 0 {
		return errors.New("neither of two right codes opened a session")
	}

	code, err := receive()
	if err != nil {
		return err
	}

	last, err := user{client: s.client}.withTokenOf(s.signInWith(ctx, code))

	return errors.Join(err, last.hasSessions(ctx, opened+1))
}
