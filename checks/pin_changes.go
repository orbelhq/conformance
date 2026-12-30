package checks

import (
	"context"
	"errors"
	"net/http"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/program"
)

// pinChanges checks who adds a PIN, who removes it, and what erases it.
func pinChanges() []Check {
	return []Check{
		{Says: "removes a PIN for its owner, and for nobody else",
			Rules: []string{"J29"}, Step: 11, Run: onPINServer(removesAPIN)},
		{Says: "erases the PINs of a user whose password changes",
			Rules: []string{"J32"}, Step: 11, Run: onPINServer(erasesPINsWithThePassword)},
		{Says: "erases the PINs of a user who chooses a new password with a code",
			Rules: []string{"J32"}, Step: 11, Run: onPINServer(whileCodesLeave(erasesPINsWithAReset))},
		{Says: "erases the PINs of a user whose email changes",
			Rules: []string{"J32"}, Step: 11, Run: onPINServer(whileCodesLeave(erasesPINsWithTheEmail))},
		{Says: "adds a PIN with a sign in of less than 10 minutes, and not with a sign in by PIN",
			Rules: []string{"J30"}, Step: 11, Run: onPINWitness(onPostgreSQLProject(asksForARecentProofBeforeAPIN))},
	}
}

func removesAPIN(ctx context.Context, server authServer) error {
	member, device, err := server.addPIN(ctx)
	err = errors.Join(
		err, server.createUser(ctx, field("email", teammateEmail), field("password", program.UserPassword)),
	)
	other, otherErr := server.userWithPassword(teammateEmail, program.UserPassword).openSession(ctx)

	if err = errors.Join(err, otherErr); err != nil {
		return err
	}

	remove := func(caller user) api.Answer { return caller.send(ctx, http.MethodDelete, pins+"/"+device.ID, "") }

	return errors.Join(
		remove(other).Refuses(http.StatusNotFound),
		server.signInWithPIN(ctx, device).Is(http.StatusCreated),
		remove(member).Is(http.StatusNoContent),
		isWrongPIN(server.signInWithPIN(ctx, device)),
	)
}

func erasesPINsWithThePassword(ctx context.Context, server authServer) error {
	member, device, err := server.addPIN(ctx)

	return errors.Join(
		err, member.chooseReplacementPassword(ctx).Is(http.StatusNoContent), isWrongPIN(server.signInWithPIN(ctx, device)),
	)
}

func erasesPINsWithAReset(ctx context.Context, server authServer) error {
	_, device, err := server.addPIN(ctx)
	code, codeErr := server.receiveCode(ctx, forgotPasswords)

	if err = errors.Join(err, codeErr); err != nil {
		return err
	}

	return errors.Join(
		server.resetPassword(ctx, code).Is(http.StatusNoContent), isWrongPIN(server.signInWithPIN(ctx, device)),
	)
}

func erasesPINsWithTheEmail(ctx context.Context, server authServer) error {
	device := devicePIN{digits: memberPIN}

	member, code, err := server.receiveNewEmailCode(ctx)
	if err != nil {
		return err
	}

	return errors.Join(
		member.choosePIN(ctx, device.digits).Read(http.StatusCreated, &device),
		member.confirmEmail(ctx, code).Is(http.StatusNoContent),
		isWrongPIN(server.signInWithPIN(ctx, device)),
	)
}

func asksForARecentProofBeforeAPIN(ctx context.Context, own project, database *databases.Database) error {
	if err := own.migrateWithOldSessionStore(ctx, database); err != nil {
		return err
	}

	return withAuthServer(nil, func(ctx context.Context, server authServer) error {
		member, device, err := server.addPIN(ctx)
		if err != nil {
			return err
		}

		openedByPIN, err := member.withTokenOf(server.signInWithPIN(ctx, device))
		isTooOld := func(answer api.Answer) error {
			return answer.RefusesWith(http.StatusForbidden, "recent_login_required")
		}

		return errors.Join(
			err,
			isTooOld(openedByPIN.choosePIN(ctx, memberPIN)),
			isTooOld(openedByPIN.chooseReplacementPassword(ctx)),
			isTooOld(openedByPIN.askForNewEmail(ctx, thirdEmail)),
			server.age(ctx, database, sessionStarts, 9),
			member.choosePIN(ctx, memberPIN).Is(http.StatusCreated),
			server.age(ctx, database, sessionStarts, 1),
			isTooOld(member.choosePIN(ctx, memberPIN)),
			user{client: server.client, token: "not-a-token"}.choosePIN(ctx, memberPIN).
				RefusesWith(http.StatusUnauthorized, "unauthenticated"),
		)
	})(ctx, own)
}
