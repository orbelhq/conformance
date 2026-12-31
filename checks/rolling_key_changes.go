package checks

import (
	"context"
	"errors"
	"maps"
	"net/http"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

// These are the settings of the two servers while AUTH_KEY changes, in the order of the page « Mettre en ligne ».
const (
	oldAuthKeyFirst = authKey + "," + replacementAuthKey
	newAuthKeyFirst = replacementAuthKey + "," + authKey
)

func rollingKeyChanges() []Check {
	return append(
		eachOn(onMFAWitness, onEachDatabase(
			Check{Says: "keeps every app while two servers restart one after the other with a new AUTH_KEY",
				Rules: []string{"J44"}, Step: 11},
			keepsAppsDuringRollingRestarts,
		)),
		Check{Says: "takes on each server the codes of the other one, while a second AUTH_KEY comes",
			Rules: []string{"J44", "J25"}, Step: 11, Run: takesCodesWhileKeysChange(authKey, oldAuthKeyFirst)},
		Check{Says: "takes on each server the codes of the other one, while the order of the two AUTH_KEY changes",
			Rules: []string{"J44", "J25"}, Step: 11, Run: takesCodesWhileKeysChange(oldAuthKeyFirst, newAuthKeyFirst)},
	)
}

// restartedServers are two servers of one project, on the same database: the second one has already restarted.
type restartedServers struct {
	before, after authServer
}

// duringRollingRestart starts a server with the first keys, then another one with the second keys beside it.
func duringRollingRestart(
	keysBefore, keysAfter string, run func(context.Context, restartedServers) error,
) func(context.Context, project) error {
	settings := program.Settings{"AUTH_KEY": keysBefore}

	return withEmptyAuthServer(settings, func(ctx context.Context, before authServer) error {
		after := before
		after.settings = maps.Clone(before.settings)
		after.settings["AUTH_KEY"] = keysAfter

		return onServer(after.settings, func(ctx context.Context, process *program.Server) error {
			after.process, after.client = process, api.Client{Address: process.Address}

			return run(ctx, restartedServers{before, after})
		})(ctx, Witness{Program: before.program})
	})
}

// keepsAppsDuringRollingRestarts adds an app on one server each time, and signs in with it on the other one.
func keepsAppsDuringRollingRestarts(ctx context.Context, own project) error {
	var first, second, third userWithApp

	err := duringRollingRestart(authKey, oldAuthKeyFirst, func(ctx context.Context, both restartedServers) (err error) {
		first, err = both.after.addAppFor(ctx, memberEmail, both.before)

		return err
	})(ctx, own)
	if err != nil {
		return err
	}

	err = duringRollingRestart(oldAuthKeyFirst, newAuthKeyFirst, func(ctx context.Context, both restartedServers) error {
		var secondErr, thirdErr error

		second, secondErr = both.after.addAppFor(ctx, teammateEmail, both.before)
		third, thirdErr = both.before.addAppFor(ctx, thirdEmail, both.after)

		// The server that had not restarted wrote with the old key after the first migrate.
		return errors.Join(secondErr, thirdErr, both.after.succeeds(ctx, program.Migrate))
	})(ctx, own)
	if err != nil {
		return err
	}

	withoutTheOldKey := func(ctx context.Context, both restartedServers) error {
		_, err := both.after.addAppFor(ctx, invitedEmail, both.before)

		return errors.Join(
			err, first.signsInOn(ctx, both.after, codeAfter), second.signsInOn(ctx, both.after, codeAfter),
			third.signsInOn(ctx, both.after, codeAfter),
		)
	}

	return duringRollingRestart(newAuthKeyFirst, replacementAuthKey, withoutTheOldKey)(ctx, own)
}

// addAppFor creates a user, adds its app on this server, and signs in with it on the other one.
func (s authServer) addAppFor(ctx context.Context, email string, other authServer) (userWithApp, error) {
	createErr := s.createUser(ctx, field("email", email), field("password", program.UserPassword))

	added, err := s.addFirstApp(ctx, s.userWithPassword(email, program.UserPassword))
	if err = errors.Join(createErr, err); err != nil {
		return added, err
	}

	return added, added.signsInOn(ctx, other, codeNow)
}

// signsInOn gives both proofs to this server. The core takes the code of a period once.
func (u userWithApp) signsInOn(ctx context.Context, server authServer, period int) error {
	code, err := u.app.waitForCode(ctx, period)
	if err != nil {
		return err
	}

	u.server, u.client = server, server.client

	return u.signInWithCode(ctx, code).Is(http.StatusCreated)
}

func takesCodesWhileKeysChange(keysBefore, keysAfter string) func(context.Context, Witness) error {
	return onAuthWitness(onSQLiteProject(duringRollingRestart(keysBefore, keysAfter, takesCodesOfTheOtherServer)))
}

// takesCodesOfTheOtherServer runs a worker with the settings of each server in turn: the worker writes the code.
func takesCodesOfTheOtherServer(ctx context.Context, both restartedServers) error {
	err := both.before.createUser(ctx, field("email", memberEmail))
	takesEachCode := func() error {
		return errors.Join(
			both.before.sendsCodeTakenBy(ctx, both.after), both.after.sendsCodeTakenBy(ctx, both.before),
		)
	}

	return errors.Join(
		err, both.before.whileWorkerRuns(ctx, takesEachCode), both.after.whileWorkerRuns(ctx, takesEachCode),
	)
}

// sendsCodeTakenBy asks this server for a code, and signs in with it on the other one.
func (s authServer) sendsCodeTakenBy(ctx context.Context, other authServer) error {
	code, err := s.receiveCode(ctx, otps)
	if err != nil {
		return err
	}

	return other.signInWith(ctx, code).Is(http.StatusCreated)
}
