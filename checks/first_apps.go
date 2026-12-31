package checks

import (
	"context"
	"errors"
	"net/http"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/program"
)

const enrollmentCodeAges = "ages/enrollment-codes.sql"

// firstApps checks who may add its first app.
func firstApps() []Check {
	return []Check{
		{Says: "adds the first app of an invited user, who chose a password by e-mail",
			Rules: []string{"J43"}, Step: 11, Run: onMFAServer(whileCodesLeave(addsTheAppOfAnInvitedUser))},
		{Says: "adds the first app of an invited user, who signs in with a code by e-mail",
			Rules: []string{"J43"}, Step: 11, Run: onMFAServer(whileCodesLeave(addsTheAppOfAnAccountThatNeverServed))},
		{Says: "asks for the code of the team once the team removed the app",
			Rules: []string{"J43"}, Step: 11, Run: onMFAServer(asksForTheCodeOfTheTeam)},
		{Says: "takes the code of the team for one day",
			Rules: []string{"J43"}, Step: 11, Run: onMFAWitness(onPostgreSQLProject(takesTheCodeOfTheTeamForADay))},
	}
}

// choosePasswordByEmail chooses `replacementPassword` with a code that this email receives.
func (s authServer) choosePasswordByEmail(ctx context.Context, email string) (user, error) {
	code, err := s.receiveCodeAt(ctx, email, func() api.Answer { return s.askForCode(ctx, forgotPasswords, email) })
	if err != nil {
		return user{}, err
	}

	return s.userWithPassword(email, replacementPassword), s.resetPassword(ctx, code).Is(http.StatusNoContent)
}

func addsTheAppOfAnInvitedUser(ctx context.Context, server authServer) error {
	err := server.createUser(ctx, field("email", invitedEmail))
	invited, passwordErr := server.choosePasswordByEmail(ctx, invitedEmail)

	if err = errors.Join(err, passwordErr); err != nil {
		return err
	}

	added, err := server.addFirstApp(ctx, invited)

	return errors.Join(err, added.isSignedIn(ctx))
}

func addsTheAppOfAnAccountThatNeverServed(ctx context.Context, server authServer) error {
	createErr := server.createUser(ctx, field("email", invitedEmail))
	code, err := server.receiveCodeOfSignIn(ctx, invitedEmail)

	if err = errors.Join(createErr, err); err != nil {
		return err
	}

	waiting, err := readWaitingSignIn(server.signInWith(ctx, code), "totp_enrollment")
	if err != nil {
		return err
	}

	return server.addApp(ctx, waiting).Is(http.StatusCreated)
}

// resetMFA removes the app of a user, and gives the code that the team tells this user.
func (s authServer) resetMFA(ctx context.Context, userID string) (string, error) {
	return textOf(s.askToResetMFA(ctx, userID), http.StatusOK, "enrollmentCode")
}

func (s authServer) askToResetMFA(ctx context.Context, userID string) api.Answer {
	return s.client.Post(ctx, users+"/"+userID+"/reset-mfa", "")
}

func (s authServer) createTeammate(ctx context.Context) (teammate user, id string, err error) {
	id, err = s.createIdentifiedUser(ctx, field("email", teammateEmail), field("password", program.UserPassword))

	return s.userWithPassword(teammateEmail, program.UserPassword), id, err
}

func asksForTheCodeOfTheTeam(ctx context.Context, server authServer) error {
	owner, id, err := server.createTeammate(ctx)
	if err != nil {
		return err
	}

	teammate, err := server.addFirstApp(ctx, owner)
	code, resetErr := server.resetMFA(ctx, id)
	waiting, signInErr := readWaitingSignIn(owner.signIn(ctx), "totp_enrollment")

	if err = errors.Join(err, resetErr, signInErr); err != nil {
		return err
	}

	err = errors.Join(
		teammate.isSignedOut(ctx),
		isWrongCode(server.giveSecondProof(ctx, waiting, teammate.app.RecoveryCodes[0])),
		server.addApp(ctx, waiting).Refuses(http.StatusForbidden),
		server.addApp(ctx, waiting, "0000").RefusesWith(http.StatusForbidden, "wrong_enrollment_code"),
	)
	_, addErr := server.addFirstApp(ctx, owner, code)

	return errors.Join(err, addErr)
}

func takesTheCodeOfTheTeamForADay(ctx context.Context, own project, database *databases.Database) error {
	return withEmptyAuthServer(nil, func(ctx context.Context, server authServer) error {
		const hours = 24

		owner, id, err := server.createTeammate(ctx)
		young, youngErr := server.resetMFA(ctx, id)

		if err = errors.Join(err, youngErr, server.age(ctx, database, enrollmentCodeAges, hours-1)); err != nil {
			return err
		}

		_, err = server.addFirstApp(ctx, owner, young)
		old, oldErr := server.resetMFA(ctx, id)
		err = errors.Join(err, oldErr, server.age(ctx, database, enrollmentCodeAges, hours))
		waiting, signInErr := readWaitingSignIn(owner.signIn(ctx), "totp_enrollment")

		if err = errors.Join(err, signInErr); err != nil {
			return err
		}

		return server.addApp(ctx, waiting, old).Refuses(http.StatusForbidden)
	})(ctx, own)
}
