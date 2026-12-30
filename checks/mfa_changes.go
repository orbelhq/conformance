package checks

import (
	"context"
	"errors"
	"maps"
	"net/http"

	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/program"
	"github.com/orbelhq/conformance/webauthn"
)

// mfaChanges checks a project that had users, and changed, before its new start.
func mfaChanges() []Check {
	return []Check{
		{Says: "ends the sessions and the PINs from before the project asked for the MFA",
			Rules: []string{"J45"}, Step: 11, Run: endsWhatCameBeforeTheMFA},
		{Says: "asks for no code after a passkey that the project exempts, unless it is from before the MFA",
			Rules: []string{"J45", "J31"}, Step: 11, Run: exemptsNewPasskeys},
		{Says: "keeps the apps when AUTH_KEY changes, and refuses to migrate without the key that hid them",
			Rules: []string{"J44"}, Step: 11, Run: onMFAWitness(onSQLiteProject(keepsAppsWithANewKey))},
	}
}

// startOf is one start of a witness, with what a check does on its server.
type startOf struct {
	witness  string
	settings program.Settings
	run      func(context.Context, authServer) error
}

// whenMFAComes runs the witness without the MFA, then the one with it, on the same database.
func whenMFAComes(before, after func(context.Context, authServer) error) func(context.Context, Witness) error {
	return onSameDatabase(startOf{witness: "auth/pins", run: before}, startOf{witness: "auth/mfa", run: after})
}

func onSameDatabase(starts ...startOf) func(context.Context, Witness) error {
	return onDatabase(
		databases.PostgreSQL(postgreSQL),
		func(ctx context.Context, witness Witness, database *databases.Database) error {
			for _, start := range starts {
				if err := start.on(database)(ctx, witness); err != nil {
					return err
				}
			}

			return nil
		})
}

func (s startOf) on(database *databases.Database) func(context.Context, Witness) error {
	settings := program.Settings{"DATABASE_URL": database.Address()}
	maps.Copy(settings, s.settings)

	return onWitnessIn(s.witness, func(ctx context.Context, witness Witness) error {
		return onProjectCopy(ctx, witness, withEmptyAuthServer(settings, whileCodesLeave(s.run)))
	})
}

func endsWhatCameBeforeTheMFA(ctx context.Context, witness Witness) error {
	var (
		device devicePIN
		tokens []string
	)

	return whenMFAComes(func(ctx context.Context, server authServer) error {
		err := server.createUser(ctx, field("email", memberEmail), field("password", program.UserPassword))
		member, added, pinErr := server.addPIN(ctx)
		openedByPIN, signInErr := member.withTokenOf(server.signInWithPIN(ctx, added))

		device, tokens = added, []string{member.token, openedByPIN.token}

		return errors.Join(err, pinErr, signInErr)
	}, func(ctx context.Context, server authServer) error {
		var failures []error
		for _, token := range tokens {
			failures = append(failures, user{client: server.client, token: token}.isSignedOut(ctx))
		}

		// The user had this password before: it is enough to add the first app.
		member, err := server.addAppOfMember(ctx)

		return errors.Join(append(
			failures, isWrongPIN(server.signInWithPIN(ctx, device)), err, member.isSignedIn(ctx),
		)...)
	})(ctx, witness)
}

// exemptsNewPasskeys adds a passkey before the MFA, and another one after a second proof.
func exemptsNewPasskeys(ctx context.Context, witness Witness) error {
	var old *webauthn.Passkey

	before := func(ctx context.Context, server authServer) error {
		err := server.createUser(ctx, field("email", memberEmail), field("password", program.UserPassword))
		_, added, addErr := server.addPasskey(ctx)
		old = added

		return errors.Join(err, addErr)
	}

	after := func(ctx context.Context, server authServer) error {
		refusal := isWrongPasskey(server.signInWithPasskey(ctx, old))

		member, err := server.addAppOfMember(ctx)
		if err = errors.Join(refusal, err); err != nil {
			return err
		}

		added, err := member.addPasskey(ctx)
		if err != nil {
			return err
		}

		opened, err := member.withTokenOf(server.signInWithPasskey(ctx, added))

		return errors.Join(err, opened.isSignedInBy(ctx, "passkey"), isWrongPasskey(server.signInWithPasskey(ctx, old)))
	}

	return onSameDatabase(
		startOf{"auth/passkeys", passkeySettings(), before}, startOf{"auth/passkeys-with-mfa", passkeySettings(), after},
	)(ctx, witness)
}

// keepsAppsWithANewKey starts with the new key and the old one, then with the new one alone.
func keepsAppsWithANewKey(ctx context.Context, own project) error {
	const (
		newKey     = "another-key-of-the-codes-of-32-c"
		unknownKey = "a-key-that-never-hid-any-secrets"
	)

	var app authenticatorApp

	err := withAuthServer(nil, func(ctx context.Context, server authServer) error {
		member, err := server.addAppOfMember(ctx)
		app = member.app

		return err
	})(ctx, own)
	if err != nil {
		return err
	}

	own.settings["AUTH_KEY"] = unknownKey
	refusal := own.refuses(ctx, "AUTH_KEY", program.Migrate)
	own.settings["AUTH_KEY"] = newKey + "," + authKey

	if err = errors.Join(refusal, own.succeeds(ctx, program.Migrate)); err != nil {
		return err
	}

	codes, err := app.waitForCodes(ctx, codeNow, codeAfter)

	return errors.Join(
		err,
		acceptsSecondProofs(newKey+","+authKey, codes[codeNow], app.RecoveryCodes[0])(ctx, own),
		acceptsSecondProofs(newKey, codes[codeAfter], app.RecoveryCodes[1])(ctx, own),
	)
}

// acceptsSecondProofs starts with these keys, and signs in the member once with each proof.
func acceptsSecondProofs(keys string, proofs ...string) func(context.Context, project) error {
	return withEmptyAuthServer(program.Settings{"AUTH_KEY": keys}, func(ctx context.Context, server authServer) error {
		member := userWithApp{user: server.member(), server: server}

		var failures []error
		for _, proof := range proofs {
			failures = append(failures, member.signInWithCode(ctx, proof).Is(http.StatusCreated))
		}

		return errors.Join(failures...)
	})
}
