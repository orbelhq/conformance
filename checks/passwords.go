package checks

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/program"
)

func passwords() []Check {
	return []Check{
		{Says: "gives with `user create` a temporary password that only serves to choose another one",
			Rules: []string{"J39"}, Step: 6, Run: onAccountServer(nil, replacesATemporaryPassword)},
		{Says: "refuses a temporary password after 7 days",
			Rules: []string{"J39"}, Step: 6, Run: onPostgreSQLAccountServer(refusesAnExpiredPassword)},
		{Says: "ends every session when `user reset-password` gives a new password",
			Rules: []string{"J39", "J32"}, Step: 6, Run: onAccountServer(nil, withMember(resetsAPassword))},
		{Says: "ends every session when the password changes",
			Rules: []string{"J3", "J32"}, Step: 6, Run: onAccountServer(nil, withMember(changesAPassword))},
		{Says: "changes no password without the current one",
			Rules: []string{"J3", "J4"}, Step: 6, Run: onAccountServer(nil, withMember(asksForTheCurrentPassword))},
		{Says: "lets a user try 10 current passwords in 15 minutes",
			Rules: []string{"J3", "H22"}, Step: 6, Run: onAccountServer(nil, withMember(limitsPasswordChanges))},
		{Says: "refuses a password that is too short, too long or well known",
			Rules: []string{"J4"}, Step: 6, Run: onAccountServer(nil, withMember(refusesWeakPasswords))},
	}
}

func replacesATemporaryPassword(ctx context.Context, server accountServer) error {
	password, err := server.issueTemporaryPassword(ctx, program.CreateMember)
	if err != nil {
		return err
	}

	member := user{client: server.client, email: memberEmail, password: password}
	next := field("newPassword", chosenPassword)

	refused := errors.Join(
		member.signIn(ctx).RefusesWith(http.StatusForbidden, "password_change_required"),
		member.signIn(ctx, field("newPassword", "too short")).RefusesWith(http.StatusUnprocessableEntity, "weak_password"),
		hasWrongCredentials(server.userWithWrongPassword(memberEmail).signIn(ctx, next)),
	)

	signedIn, err := member.openSession(ctx, next)
	refused = errors.Join(refused, err, signedIn.isSignedIn(ctx), member.cannotSignIn(ctx))

	member.password = chosenPassword
	_, err = member.openSession(ctx)

	return errors.Join(refused, err)
}

func refusesAnExpiredPassword(ctx context.Context, server accountServer, database *databases.Database) error {
	password, err := server.issueTemporaryPassword(ctx, program.CreateMember)
	if err != nil {
		return err
	}

	member := user{client: server.client, email: memberEmail, password: password}
	moveDays := func(days int) error {
		failures := make([]error, 0, days)
		for range days {
			failures = append(failures, server.moveEndsOneDayEarlier(ctx, database, "temporary_passwords.sql"))
		}

		return errors.Join(failures...)
	}

	return errors.Join(
		moveDays(6),
		member.signIn(ctx).RefusesWith(http.StatusForbidden, "password_change_required"),
		moveDays(1),
		member.signIn(ctx, field("newPassword", chosenPassword)).
			RefusesWith(http.StatusForbidden, "temporary_password_expired"),
	)
}

func resetsAPassword(ctx context.Context, server accountServer, member user) error {
	password, err := server.issueTemporaryPassword(ctx, program.ResetMemberPassword)
	if err != nil {
		return err
	}

	reset := member
	reset.password = password

	return errors.Join(
		member.isSignedOut(ctx),
		member.cannotSignIn(ctx),
		reset.signIn(ctx).RefusesWith(http.StatusForbidden, "password_change_required"),
	)
}

func changesAPassword(ctx context.Context, _ accountServer, member user) error {
	phone, err := member.openSession(ctx)
	if err != nil {
		return err
	}

	changed := member.changePassword(ctx, replacementPassword).Is(http.StatusNoContent)
	after := member
	after.password = replacementPassword

	_, err = after.openSession(ctx)

	return errors.Join(changed, member.isSignedOut(ctx), phone.isSignedOut(ctx), member.cannotSignIn(ctx), err)
}

func asksForTheCurrentPassword(ctx context.Context, _ accountServer, member user) error {
	sends := func(body string) api.Answer { return member.send(ctx, http.MethodPost, passwordChanges, body) }
	empty := member
	empty.password = ""

	return errors.Join(
		sends("{"+field("newPassword", replacementPassword)+"}").Blames("currentPassword: required"),
		empty.changePassword(ctx, replacementPassword).Refuses(http.StatusUnprocessableEntity),
		member.changePassword(ctx, "").Refuses(http.StatusUnprocessableEntity),
		member.isSignedIn(ctx),
	)
}

func limitsPasswordChanges(ctx context.Context, server accountServer, member user) error {
	const maximum = 10

	mistaken := server.userWithWrongPassword(memberEmail)
	mistaken.token = member.token

	failures := make([]error, 0, maximum)
	for range maximum {
		failures = append(
			failures,
			mistaken.changePassword(ctx, replacementPassword).RefusesWith(http.StatusUnprocessableEntity, "wrong_credentials"),
		)
	}

	return errors.Join(append(
		failures,
		// The right password is refused too: otherwise the limit would not stop who guesses it.
		isRateLimited(member.changePassword(ctx, replacementPassword)),
		member.isSignedIn(ctx),
	)...)
}

func refusesWeakPasswords(ctx context.Context, _ accountServer, member user) error {
	const shortest, longest = 12, 128

	// The last three are in the list of the 100,000 most used passwords of the NCSC.
	weak := []string{
		strings.Repeat("é", shortest-1),
		strings.Repeat("é", longest+1),
		"1q2w3e4r5t6y",
		"qwerty123456",
		"123456654321",
	}

	failures := make([]error, 0, len(weak))
	for _, password := range weak {
		failures = append(
			failures,
			member.changePassword(ctx, password).RefusesWith(http.StatusUnprocessableEntity, "weak_password"),
		)
	}

	for _, length := range []int{shortest, longest} {
		accepted := string([]rune(strings.Repeat("ab7é", length))[:length])
		failures = append(failures, member.changePassword(ctx, accepted).Is(http.StatusNoContent))
		member.password = accepted

		signedIn, err := member.openSession(ctx)
		failures = append(failures, err)
		member = signedIn
	}

	return errors.Join(failures...)
}
