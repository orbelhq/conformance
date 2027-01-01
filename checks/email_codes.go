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

// triesPerCode is how often a person can type a code.
const triesPerCode = 5

func emailCodes() []Check {
	return slices.Concat(
		[]Check{
			{Says: "opens one session with a code of 8 digits that arrives by e-mail",
				Rules: []string{"J21", "J23"}, Step: 11, Run: onAuthServer(nil, signsInOnceWithACode)},
			{Says: "accepts the right code at the fifth try",
				Rules: []string{"J23"}, Step: 11, Run: onAuthServer(nil, acceptsTheFifthTry)},
			{Says: "refuses the right code after 5 wrong tries",
				Rules: []string{"J23"}, Step: 11, Run: onAuthServer(nil, refusesTheSixthTry)},
			{Says: "refuses a code after 10 minutes, and not before",
				Rules: []string{"J23"}, Step: 11, Run: onAuthWitness(onPostgreSQLProject(refusesAnOldCode))},
			{Says: "keeps a code when the user asks for another one",
				Rules: []string{"J23", "J24"}, Step: 11, Run: onAuthServer(nil, keepsTheFirstCode)},
			{Says: "refuses a code with the id of another request",
				Rules: []string{"J24"}, Step: 11, Run: onAuthServer(nil, tiesACodeToItsRequest)},
			{Says: "refuses a code to sign in for a new password, and the other way round",
				Rules: []string{"J24"}, Step: 11, Run: onAuthServer(nil, tiesACodeToItsUse)},
		},
		onEachDatabaseWithAuth(
			Check{Says: "opens one session when a code arrives several times at once", Rules: []string{"J23"}, Step: 11},
			opensOneSessionAtOnce,
		),
		onEachDatabaseWithAuth(
			Check{Says: "counts the tries of a code that arrive at once", Rules: []string{"J23"}, Step: 11},
			countsTriesOfACodeAtOnce,
		),
	)
}

func signsInOnceWithACode(ctx context.Context, server authServer) error {
	code, err := server.receiveCode(ctx, otps)
	if err != nil {
		return err
	}

	var opened newSession

	err = server.signInWith(ctx, code).Read(http.StatusCreated, &opened)
	member := user{client: server.client, token: opened.Token}

	return errors.Join(err, member.isSignedInBy(ctx, "email_otp"), isWrongCode(server.signInWith(ctx, code)))
}

func acceptsTheFifthTry(ctx context.Context, server authServer) error {
	code, err := server.receiveCode(ctx, otps)
	if err != nil {
		return err
	}

	return errors.Join(
		server.sendWrongCodes(ctx, code, triesPerCode-1), server.signInWith(ctx, code).Is(http.StatusCreated),
	)
}

func refusesTheSixthTry(ctx context.Context, server authServer) error {
	code, err := server.receiveCode(ctx, otps)
	if err != nil {
		return err
	}

	return errors.Join(
		server.sendWrongCodes(ctx, code, triesPerCode), isWrongCode(server.signInWith(ctx, code)),
	)
}

func (s authServer) sendWrongCodes(ctx context.Context, code receivedCode, times int) error {
	var failures []error
	for range times {
		failures = append(failures, isWrongCode(s.signInWith(ctx, code.wrong())))
	}

	return errors.Join(failures...)
}

func refusesAnOldCode(ctx context.Context, own project, database *databases.Database) error {
	return withAuthServer(nil, whileCodesLeave(func(ctx context.Context, server authServer) error {
		const minutes = int(lifetimeOfCode / time.Minute)

		young, err := server.receiveCode(ctx, otps)
		if err != nil {
			return err
		}

		err = errors.Join(
			server.age(ctx, database, codeAges, minutes-1), server.signInWith(ctx, young).Is(http.StatusCreated),
		)
		old, oldErr := server.receiveCode(ctx, otps)

		if err = errors.Join(err, oldErr); err != nil {
			return err
		}

		return errors.Join(server.age(ctx, database, codeAges, minutes), isWrongCode(server.signInWith(ctx, old)))
	}))(ctx, own)
}

func keepsTheFirstCode(ctx context.Context, server authServer) error {
	first, err := server.receiveCode(ctx, otps)
	second, secondErr := server.receiveCode(ctx, otps)

	if err = errors.Join(err, secondErr); err != nil {
		return err
	}

	return errors.Join(
		server.signInWith(ctx, first).Is(http.StatusCreated), server.signInWith(ctx, second).Is(http.StatusCreated),
	)
}

// tiesACodeToItsRequest gives the digits of the first code with the second request.
func tiesACodeToItsRequest(ctx context.Context, server authServer) error {
	first, err := server.receiveCode(ctx, otps)
	second, secondErr := server.receiveCode(ctx, otps)

	if err = errors.Join(err, secondErr); err != nil {
		return err
	}

	mixed := receivedCode{requestID: second.requestID, digits: first.digits}

	return errors.Join(isWrongCode(server.signInWith(ctx, mixed)), server.signInWith(ctx, second).Is(http.StatusCreated))
}

// tiesACodeToItsUse ends with each code where it belongs: it was refused elsewhere, and it was right.
func tiesACodeToItsUse(ctx context.Context, server authServer) error {
	toSignIn, err := server.receiveCode(ctx, otps)
	if err != nil {
		return err
	}

	err = errors.Join(
		isWrongCode(server.resetPassword(ctx, toSignIn)),
		server.userWithPassword(memberEmail, program.UserPassword).signIn(ctx).Is(http.StatusCreated),
		server.signInWith(ctx, toSignIn).Is(http.StatusCreated),
	)
	toReset, resetErr := server.receiveCode(ctx, forgotPasswords)

	if err = errors.Join(err, resetErr); err != nil {
		return err
	}

	return errors.Join(
		isWrongCode(server.signInWith(ctx, toReset)),
		server.resetPassword(ctx, toReset).Is(http.StatusNoContent),
	)
}

func opensOneSessionAtOnce(ctx context.Context, server authServer) error {
	code, err := server.receiveCode(ctx, otps)
	if err != nil {
		return err
	}

	answers := atOnce(triesPerCode, func() api.Answer { return server.signInWith(ctx, code) })

	opened, err := countOf(answers, http.StatusCreated, http.StatusUnauthorized)
	if opened != 1 {
		err = errors.Join(err, fmt.Errorf("one code opened %d sessions", opened))
	}

	return errors.Join(err, checkEachWithStatus(answers, http.StatusUnauthorized, isWrongCode))
}

// countsTriesOfACodeAtOnce sends the right code last: a core that lost one of the tries accepts it.
func countsTriesOfACodeAtOnce(ctx context.Context, server authServer) error {
	code, err := server.receiveCode(ctx, otps)
	if err != nil {
		return err
	}

	answers := atOnce(triesPerCode, func() api.Answer { return server.signInWith(ctx, code.wrong()) })
	answers = append(answers, server.signInWith(ctx, code))

	failures := make([]error, len(answers))
	for number, answer := range answers {
		failures[number] = isWrongCode(answer)
	}

	return errors.Join(failures...)
}
