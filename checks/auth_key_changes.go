package checks

import (
	"context"
	"errors"
	"net/http"

	"github.com/orbelhq/conformance/program"
)

const (
	replacementAuthKey = "another-key-of-the-codes-of-32-c"
	unknownAuthKey     = "a-key-that-never-hid-any-secrets"
)

// appleTokensAfterAuthKeyChange checks that the token of Apple follows a change of AUTH_KEY.
func (s *sharedProviders) appleTokensAfterAuthKeyChange() []Check {
	return []Check{
		{Says: "still tells Apple when AUTH_KEY changed, before the user was erased or after",
			Rules: []string{"J52", "J44"}, Step: 11, Run: onProviderWitness(onSQLiteProject(s.tellsAppleWithANewKey))},
		{Says: "refuses to migrate when no AUTH_KEY opens the token of Apple of a user",
			Rules: []string{"J52", "J44"}, Step: 11, Run: onProviderWitness(onSQLiteProject(
				s.refusesToLoseATokenOfApple(func(context.Context, appleUser) error { return nil })))},
		{Says: "refuses to migrate when no AUTH_KEY opens the token of an erased user, and Apple does not know yet",
			Rules: []string{"J52", "J44"}, Step: 11, Run: onProviderWitness(onSQLiteProject(
				s.refusesToLoseATokenOfApple(erasesWithoutAWorker)))},
	}
}

// tellsAppleWithANewKey erases one user before the change, while no worker runs, and another one after it.
func (s *sharedProviders) tellsAppleWithANewKey(ctx context.Context, own project) error {
	return s.together(ctx, func(providers trustedProviders) error {
		var before, after appleUser

		if err := providers.serve(keepSettings, func(ctx context.Context, server serverWithProviders) error {
			var err error

			before, after, err = server.addTwoAppleUsers(ctx)

			return errors.Join(err, erasesWithoutAWorker(ctx, before))
		})(ctx, own); err != nil {
			return err
		}

		own.settings["AUTH_KEY"] = replacementAuthKey + "," + authKey
		if err := own.succeeds(ctx, program.Migrate); err != nil {
			return err
		}

		return providers.serveEmpty(replaceAuthKey, whileCodesLeave(tellsAppleAboutBoth(before, after)))(ctx, own)
	})
}

// erasesWithoutAWorker proves that the server leaves the work to the worker.
func erasesWithoutAWorker(ctx context.Context, erased appleUser) error {
	return errors.Join(erased.erase(ctx).Is(http.StatusNoContent), sleep(ctx, quietTime), erased.given.CheckNotRevoked())
}

func keepSettings(program.Settings) {}

func replaceAuthKey(settings program.Settings) { settings["AUTH_KEY"] = replacementAuthKey }

// addTwoAppleUsers runs the worker for this time only.
func (s serverWithProviders) addTwoAppleUsers(ctx context.Context) (first, second appleUser, err error) {
	err = s.whileWorkerRuns(ctx, func() error {
		var firstErr, secondErr error

		first, firstErr = s.addAppleUser(ctx, teammateEmail, appleApplication)
		second, secondErr = s.addAppleUser(ctx, thirdEmail, appleApplication)

		return errors.Join(firstErr, secondErr)
	})

	return first, second, err
}

func tellsAppleAboutBoth(first, second appleUser) func(context.Context, serverWithProviders) error {
	return func(ctx context.Context, server serverWithProviders) error {
		second.client = server.client

		return errors.Join(
			second.erase(ctx).Is(http.StatusNoContent), isRevoked(ctx, first.given), isRevoked(ctx, second.given),
		)
	}
}

// refusesToLoseATokenOfApple changes the key after something happened to the user, while no worker runs.
func (s *sharedProviders) refusesToLoseATokenOfApple(
	happens func(context.Context, appleUser) error,
) func(context.Context, project) error {
	return func(ctx context.Context, own project) error {
		if err := s.withServer(func(ctx context.Context, server serverWithProviders) error {
			var added appleUser

			err := server.whileWorkerRuns(ctx, func() error {
				var addErr error

				added, addErr = server.addAppleUser(ctx, teammateEmail, appleApplication)

				return addErr
			})

			return errors.Join(err, happens(ctx, added))
		})(ctx, own); err != nil {
			return err
		}

		own.settings["AUTH_KEY"] = replacementAuthKey + "," + unknownAuthKey

		return own.refuses(ctx, "AUTH_KEY", program.Migrate)
	}
}
