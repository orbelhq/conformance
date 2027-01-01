package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/orbelhq/conformance/api"
)

func secondProofs() []Check {
	return slices.Concat(
		onEachDatabaseWithMFA(
			Check{Says: "opens a session with a password, then the code of an app", Rules: []string{"J31", "J42"}, Step: 11},
			opensASessionWithTwoProofs,
		),
		onEachDatabaseWithMFA(
			Check{Says: "takes a code of an app once, even at the same time",
				Rules: []string{"J42"}, Step: 11},
			takesAnAppCodeOnce,
		),
		onEachDatabaseWithMFA(
			Check{Says: "takes a recovery code once, even at the same time", Rules: []string{"J42"}, Step: 11},
			takesARecoveryCodeOnce,
		),
		[]Check{
			{Says: "asks for the second proof after a code by e-mail, and not after a PIN that the project exempts",
				Rules: []string{"J31", "J45"}, Step: 11, Run: onMFAServer(whileCodesLeave(exemptsOnlyThePIN))},
			{Says: "accepts the code of an app 30 seconds before and after its moment, and not 60",
				Rules: []string{"J42"}, Step: 11, Run: onMFAServer(acceptsCodesOf30SecondsAround)},
			{Says: "never replaces an app without its code",
				Rules: []string{"J42"}, Step: 11, Run: onMFAServer(keepsTheAppInPlace)},
			{Says: "refuses to start with an exemption that no route uses",
				Rules: []string{"J31"}, Step: 11, Run: refusesAuthProject("mfa-exemption-without-route")},
		},
	)
}

func onMFAWitness(run func(context.Context, Witness) error) func(context.Context, Witness) error {
	return onWitnessIn("auth/mfa", run)
}

func onMFAServer(run func(context.Context, authServer) error) func(context.Context, Witness) error {
	return onMFAWitness(onSQLiteProject(withAuthServer(nil, run)))
}

func onEachDatabaseWithMFA(check Check, run func(context.Context, authServer) error) []Check {
	return eachOn(onMFAWitness, onEachDatabase(check, withAuthServer(nil, run)))
}

func opensASessionWithTwoProofs(ctx context.Context, server authServer) error {
	member, err := server.addAppOfMember(ctx)
	if err != nil {
		return err
	}

	waiting, err := member.giveFirstProof(ctx)
	if err != nil {
		return err
	}

	// This token is no session.
	refusal := user{client: server.client, token: waiting.Token}.isSignedOut(ctx)
	again, err := member.withTokenOf(server.giveSecondProof(ctx, waiting, member.app.RecoveryCodes[0]))

	return errors.Join(
		refusal, member.app.hasTenRecoveryCodes(),
		member.isSignedInBy(ctx, "password+mfa"),
		err, again.isSignedInBy(ctx, "password+mfa"),
		isWrongCode(member.signInWithCode(ctx, wrongAppCode)),
	)
}

// takesAnAppCodeOnce gives twice the code of this moment, then the next one several times together.
func takesAnAppCodeOnce(ctx context.Context, server authServer) error {
	member, err := server.addAppOfMember(ctx)
	if err != nil {
		return err
	}

	codes, err := member.app.waitForCodes(ctx, codeNow, codeAfter)

	return errors.Join(
		err,
		member.signInWithCode(ctx, codes[codeNow]).Is(http.StatusCreated),
		isWrongCode(member.signInWithCode(ctx, codes[codeNow])),
		member.opensOneSessionWith(ctx, codes[codeAfter]),
	)
}

// acceptsCodesOf30SecondsAround gives the old codes to an app that never served: once a code served, a core can refuse
// all those before it.
func acceptsCodesOf30SecondsAround(ctx context.Context, server authServer) error {
	const tooLate, tooEarly = 2 * codeBefore, 2 * codeAfter

	member := userWithApp{user: server.member(), server: server}

	waiting, err := readWaitingSignIn(member.signIn(ctx), "totp_enrollment")
	if err != nil {
		return err
	}

	if member.app, err = readAuthenticatorApp(server.addApp(ctx, waiting)); err != nil {
		return err
	}

	codes, err := member.app.waitForCodes(ctx, tooLate, codeBefore, codeAfter, tooEarly)

	return errors.Join(
		err,
		isWrongCode(server.giveSecondProof(ctx, waiting, codes[tooLate])),
		server.giveSecondProof(ctx, waiting, codes[codeBefore]).Is(http.StatusCreated),
		isWrongCode(member.signInWithCode(ctx, codes[tooEarly])),
		member.signInWithCode(ctx, codes[codeAfter]).Is(http.StatusCreated),
	)
}

func takesARecoveryCodeOnce(ctx context.Context, server authServer) error {
	member, err := server.addAppOfMember(ctx)
	if err != nil {
		return err
	}

	code := member.app.RecoveryCodes[0]

	return errors.Join(member.opensOneSessionWith(ctx, code), isWrongCode(member.signInWithCode(ctx, code)))
}

// opensOneSessionWith gives the same code to several sign ins at the same time.
func (u userWithApp) opensOneSessionWith(ctx context.Context, code string) error {
	const together = 5

	started := make(chan waitingSignIn, together)

	for range together {
		waiting, err := u.giveFirstProof(ctx)
		if err != nil {
			return err
		}

		started <- waiting
	}

	answers := atOnce(together, func() api.Answer { return u.server.giveSecondProof(ctx, <-started, code) })

	opened, err := countOf(answers, http.StatusCreated, http.StatusUnauthorized)

	return errors.Join(
		err, onlyOneOpened(opened), checkEachWithStatus(answers, http.StatusUnauthorized, isWrongCode),
	)
}

func exemptsOnlyThePIN(ctx context.Context, server authServer) error {
	member, err := server.addAppOfMember(ctx)
	code, codeErr := server.receiveCode(ctx, otps)

	if err = errors.Join(err, codeErr); err != nil {
		return err
	}

	waiting, err := readWaitingSignIn(server.signInWith(ctx, code), "totp")
	if err != nil {
		return err
	}

	device := devicePIN{digits: memberPIN}
	pinErr := member.choosePIN(ctx, device.digits).Read(http.StatusCreated, &device)

	return errors.Join(
		pinErr, server.signInWithPIN(ctx, device).Is(http.StatusCreated),
		server.giveSecondProof(ctx, waiting, member.app.RecoveryCodes[0]).Is(http.StatusCreated),
	)
}

func keepsTheAppInPlace(ctx context.Context, server authServer) error {
	member, err := server.addAppOfMember(ctx)
	if err != nil {
		return err
	}

	waiting, err := member.giveFirstProof(ctx)
	if err != nil {
		return err
	}

	return errors.Join(
		server.addApp(ctx, waiting).RefusesWith(http.StatusConflict, "authenticator_exists"),
		member.signInWithCode(ctx, member.app.RecoveryCodes[0]).Is(http.StatusCreated),
	)
}

func onlyOneOpened(sessions int) error {
	if sessions != 1 {
		return fmt.Errorf("the same code opened %d sessions, expected 1", sessions)
	}

	return nil
}
