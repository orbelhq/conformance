package checks

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/orbelhq/conformance/program"
)

// appleNotices checks that Apple learns of every account that a user of the project no longer has.
func (s *sharedProviders) appleNotices() []Check {
	return []Check{
		{Says: "tells Apple when a user removes the linked account, or changes or resets the password",
			Rules: []string{"J52", "J32"}, Step: 11, Run: s.onServer(whileCodesLeave(tellsAppleAboutRemovedLinks))},
		{Says: "tells Apple with a key that the settings hold on one line",
			Rules: []string{"J52"}, Step: 11, Run: onProviderWitness(onSQLiteProject(
				s.withChangedServer(keyOnOneLine, whileCodesLeave(tellsAppleAboutRemovedLinks))))},
		{Says: "still tells Apple once the project has no line for Apple, but its three settings of Apple",
			Rules: []string{"J52"}, Step: 11, Run: s.tellsAppleWithoutItsLine},
	}
}

func keyOnOneLine(settings program.Settings) {
	settings["APPLE_PRIVATE_KEY"] = strings.ReplaceAll(settings["APPLE_PRIVATE_KEY"], "\n", `\n`)
}

func tellsAppleAboutRemovedLinks(ctx context.Context, server serverWithProviders) error {
	first, err := server.addAppleUser(ctx, teammateEmail, appleApplication)
	second, secondErr := server.addAppleUser(ctx, thirdEmail, applePhoneApplication)

	if err = errors.Join(err, secondErr); err != nil {
		return err
	}

	return errors.Join(
		first.removeLinkTo(ctx, "apple").Is(http.StatusNoContent), isRevoked(ctx, first.given),
		second.given.CheckNotRevoked(),
		second.chooseReplacementPassword(ctx).Is(http.StatusNoContent), isRevoked(ctx, second.given),
		tellsAppleAboutAResetPassword(ctx, server),
	)
}

func tellsAppleAboutAResetPassword(ctx context.Context, server serverWithProviders) error {
	who := server.onApple(randomText())
	member, err := server.member().openSession(ctx)
	linkErr := server.link(ctx, member, who).Is(http.StatusCreated)
	given, signInErr := server.signInWithApple(ctx, who)

	if err = errors.Join(err, linkErr, signInErr, hasRefreshToken(ctx, given)); err != nil {
		return err
	}

	return errors.Join(server.resetForgottenPassword(ctx), isRevoked(ctx, given))
}

// tellsAppleWithoutItsLine adds the users with one witness, and removes them with another, on the same database.
func (s *sharedProviders) tellsAppleWithoutItsLine(ctx context.Context, witness Witness) error {
	return s.together(ctx, func(providers trustedProviders) error {
		var first, second appleUser

		return onSameDatabase(
			startOf{"auth/google-and-apple", providers.serve(keepSettings, func(
				ctx context.Context, server serverWithProviders,
			) error {
				var err error

				first, second, err = server.addTwoAppleUsers(ctx)

				return err
			})},
			startOf{"auth/without-google-and-apple", providers.serveEmpty(removeApplications, whileCodesLeave(func(
				ctx context.Context, server serverWithProviders,
			) error {
				first.client, second.client = server.client, server.client

				return errors.Join(
					first.erase(ctx).Is(http.StatusNoContent), isRevoked(ctx, first.given),
					second.chooseReplacementPassword(ctx).Is(http.StatusNoContent), isRevoked(ctx, second.given),
				)
			}))},
		)(ctx, witness)
	})
}

// removeApplications keeps what signs the calls to Apple.
func removeApplications(settings program.Settings) {
	delete(settings, "GOOGLE_CLIENT_IDS")
	delete(settings, "APPLE_CLIENT_IDS")
}
