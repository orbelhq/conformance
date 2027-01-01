package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/program"
)

const (
	secondProofsPerHour = 20
	triesPerSignIn      = 5
	minutesPerSignIn    = 10
	// wrongAppCode is a code of an app only by chance: three codes out of a million are right.
	wrongAppCode = "000000"

	waitingSignInAges = "ages/waiting-sign-ins.sql"
)

// waitingSignIns checks what ends a sign in before its second proof.
func waitingSignIns() []Check {
	return []Check{
		{Says: "ends a sign in that waits after 5 tries",
			Rules: []string{"J31"}, Step: 11, Run: onMFAServer(endsASignInAfterFiveTries)},
		{Says: "ends a sign in that waits after 10 minutes",
			Rules: []string{"J31"}, Step: 11, Run: onMFAWitness(onPostgreSQLProject(endsAnOldSignIn))},
		{Says: "accepts 20 second proofs per hour for an account",
			Rules: []string{"J42"}, Step: 11, Run: onMFAWitness(onSQLiteProject(limitsSecondProofs))},
		{Says: "ends a sign in that waits after 5 tries at the same time",
			Rules: []string{"J31"}, Step: 11, Run: onMFAWitness(onPostgreSQLProject(limitsTriesAtOnce))},
		{Says: "ends the sign ins that wait when a session changes the password, and still asks for the app",
			Rules: []string{"J32"}, Step: 11, Run: endsWaitingSignInsWith(changePasswordInASession)},
		{Says: "ends the sign ins that wait when a code by e-mail changes the password, and still asks for the app",
			Rules: []string{"J32"}, Step: 11, Run: endsWaitingSignInsWith(changePasswordByEmail)},
		{Says: "ends the sign ins that wait when the email changes, and still asks for the app",
			Rules: []string{"J32"}, Step: 11, Run: endsWaitingSignInsWith(changeEmail)},
	}
}

// limitsSecondProofs gives each code from another address: the limit belongs to the account. The proof that added the
// app is one of the 20.
func limitsSecondProofs(ctx context.Context, own project) error {
	return withAuthServer(
		program.Settings{"TRUSTED_PROXIES": "127.0.0.1"},
		func(ctx context.Context, server authServer) error {
			member, err := server.addAppOfMember(ctx)
			if err != nil {
				return err
			}

			var answers []api.Answer

			for signIn := range secondProofsPerHour/triesPerSignIn + 1 {
				more, signInErr := member.giveWrongCodes(ctx, signIn)
				answers, err = append(answers, more...), errors.Join(err, signInErr)
			}

			teammate, _, teammateErr := server.createTeammate(ctx)
			_, otherErr := server.addFirstApp(ctx, teammate)

			return errors.Join(err, areLimitedPerHour(answers), teammateErr, otherErr)
		},
	)(ctx, own)
}

func areLimitedPerHour(answers []api.Answer) error {
	read := slices.IndexFunc(answers, func(one api.Answer) bool { return isWrongCode(one) != nil })
	if read < 0 {
		return fmt.Errorf("%d wrong codes were read, and none was refused", len(answers))
	}

	if read != secondProofsPerHour && read != secondProofsPerHour-1 {
		return fmt.Errorf("%d wrong codes were read, expected %d with the right one", read, secondProofsPerHour)
	}

	return isRateLimitedFor(answers[read], time.Hour)
}

// giveWrongCodes gives one sign in all the codes that it accepts, each from another address.
func (u userWithApp) giveWrongCodes(ctx context.Context, signIn int) ([]api.Answer, error) {
	addressOf := func(try int) string { return fmt.Sprintf("203.0.113.%d", signIn*triesPerSignIn+try+1) }

	waiting, err := readWaitingSignIn(u.signInFrom(ctx, addressOf(0)), "totp")

	var answers []api.Answer
	for try := range triesPerSignIn {
		answers = append(answers, addressedCaller{u.client, addressOf(try)}.send(ctx, secondProof(waiting, wrongAppCode)))
	}

	return answers, err
}

// limitsTriesAtOnce stays under the 20 tries of the account.
func limitsTriesAtOnce(ctx context.Context, own project, _ *databases.Database) error {
	return withAuthServer(nil, func(ctx context.Context, server authServer) error {
		const together = 3 * triesPerSignIn

		member, err := server.addAppOfMember(ctx)
		if err != nil {
			return err
		}

		waiting, err := member.giveFirstProof(ctx)
		if err != nil {
			return err
		}

		answers := atOnce(together, func() api.Answer { return server.giveSecondProof(ctx, waiting, wrongAppCode) })
		err = areReadUntilTheLastTry(answers)

		// A code that received 503 may not count: these ones take the tries that remain.
		for range triesPerSignIn {
			err = errors.Join(err, server.giveSecondProof(ctx, waiting, wrongAppCode).Failure())
		}

		return errors.Join(err, signInHasExpired(server.giveSecondProof(ctx, waiting, member.app.RecoveryCodes[0])))
	})(ctx, own)
}

// areReadUntilTheLastTry lets the core answer 503 to some of the codes: the others can hold the sign in.
func areReadUntilTheLastTry(answers []api.Answer) error {
	var read, busy int

	var failures []error

	for _, answer := range answers {
		switch {
		case isWrongCode(answer) == nil:
			read++
		case isBusy(answer) == nil:
			busy++
		default:
			failures = append(failures, signInHasExpired(answer))
		}
	}

	if read > triesPerSignIn || read+busy < triesPerSignIn {
		failures = append(failures, fmt.Errorf("%d codes were read together, expected %d", read, triesPerSignIn))
	}

	return errors.Join(failures...)
}

func signInHasExpired(answer api.Answer) error {
	return answer.RefusesWith(http.StatusUnauthorized, "sign_in_expired")
}

func endsASignInAfterFiveTries(ctx context.Context, server authServer) error {
	member, err := server.addAppOfMember(ctx)
	if err != nil {
		return err
	}

	almost, err := member.giveFirstProof(ctx)
	over, overErr := member.giveFirstProof(ctx)
	codes := member.app.RecoveryCodes

	return errors.Join(
		err, overErr,
		server.giveWrongProofs(ctx, almost, triesPerSignIn-1),
		server.giveSecondProof(ctx, almost, codes[0]).Is(http.StatusCreated),
		server.giveWrongProofs(ctx, over, triesPerSignIn),
		signInHasExpired(server.giveSecondProof(ctx, over, codes[1])),
	)
}

func (s authServer) giveWrongProofs(ctx context.Context, waiting waitingSignIn, times int) error {
	var failures []error
	for range times {
		failures = append(failures, isWrongCode(s.giveSecondProof(ctx, waiting, wrongAppCode)))
	}

	return errors.Join(failures...)
}

func endsAnOldSignIn(ctx context.Context, own project, database *databases.Database) error {
	return withAuthServer(nil, func(ctx context.Context, server authServer) error {
		member, err := server.addAppOfMember(ctx)
		if err != nil {
			return err
		}

		young, err := member.giveFirstProof(ctx)
		if err != nil {
			return err
		}

		if left := time.Until(young.ExpiresAt); (left - minutesPerSignIn*time.Minute).Abs() > time.Minute {
			return fmt.Errorf("the sign in waits for %s, expected %d minutes", left, minutesPerSignIn)
		}

		codes := member.app.RecoveryCodes
		err = errors.Join(
			server.age(ctx, database, waitingSignInAges, minutesPerSignIn-1),
			server.giveSecondProof(ctx, young, codes[0]).Is(http.StatusCreated),
		)
		old, oldErr := member.giveFirstProof(ctx)

		return errors.Join(
			err, oldErr, server.age(ctx, database, waitingSignInAges, minutesPerSignIn),
			signInHasExpired(server.giveSecondProof(ctx, old, codes[1])),
		)
	})(ctx, own)
}

// endsWaitingSignInsWith runs a change of the account, which gives the user with its new password or email.
func endsWaitingSignInsWith(
	change func(context.Context, authServer, userWithApp) (user, error),
) func(context.Context, Witness) error {
	return onMFAServer(whileCodesLeave(func(ctx context.Context, server authServer) error {
		member, err := server.addAppOfMember(ctx)
		if err != nil {
			return err
		}

		waiting, err := member.giveFirstProof(ctx)
		if err != nil {
			return err
		}

		changed, err := change(ctx, server, member)
		member.user = changed

		return errors.Join(
			err,
			signInHasExpired(server.giveSecondProof(ctx, waiting, member.app.RecoveryCodes[0])),
			member.signInWithCode(ctx, member.app.RecoveryCodes[0]).Is(http.StatusCreated),
		)
	}))
}

func changePasswordInASession(ctx context.Context, server authServer, member userWithApp) (user, error) {
	err := member.chooseReplacementPassword(ctx).Is(http.StatusNoContent)

	return server.userWithPassword(memberEmail, replacementPassword), err
}

func changePasswordByEmail(ctx context.Context, server authServer, _ userWithApp) (user, error) {
	return server.choosePasswordByEmail(ctx, memberEmail)
}

func changeEmail(ctx context.Context, server authServer, member userWithApp) (user, error) {
	code, err := server.receiveCodeAt(ctx, newEmail, func() api.Answer { return member.askForNewEmail(ctx, newEmail) })
	if err != nil {
		return member.user, err
	}

	return server.userWithPassword(newEmail, program.UserPassword), member.confirmEmail(ctx, code).Is(http.StatusNoContent)
}
