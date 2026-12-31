package checks

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/orbelhq/conformance/openid"
	"github.com/orbelhq/conformance/program"
)

// appleTokens checks what Apple learns when the project erases a user.
func (s *sharedProviders) appleTokens() []Check {
	return slices.Concat(
		s.appleTokensAfterAuthKeyChange(),
		s.onEachDatabase(
			Check{Says: "tells Apple in the background that a user was erased, for the application that this user had",
				Rules: []string{"J52"}, Step: 11},
			whileCodesLeave(tellsAppleAboutErasedUsers),
		),
		[]Check{
			{Says: "erases a user while Apple does not answer, and tells Apple again later",
				Rules: []string{"J52"}, Step: 11, Run: s.onServer(whileCodesLeave(erasesWhileAppleIsSilent))},
			{Says: "signs in a user while Apple does not give its token, and asks for it at the next sign in",
				Rules: []string{"J52"}, Step: 11, Run: s.onServer(whileCodesLeave(asksForTheTokenAgain))},
			{Says: "signs in a user whose code Apple refuses",
				Rules: []string{"J52"}, Step: 11, Run: s.onServer(signsInWithARefusedCode)},
			{Says: "keeps the token of Apple, while the user is there and until Apple knows, in no form that anybody can read",
				Rules: []string{"J52"}, Step: 11, Run: onProviderWitness(onSQLiteProject(
					s.withChangedServer(writesEverything, hidesTheTokenOfApple)))},
		},
	)
}

// longestWaitForApple leaves time for a silent call, then for the first new try of a job.
const longestWaitForApple = 4 * time.Minute

func writesEverything(settings program.Settings) { settings["LOG_LEVEL"] = "debug" }

// useAppleButton gives what the button of Apple gives to the application, as the body of a sign in.
func (s serverWithProviders) useAppleButton(ctx context.Context, who identity) (*openid.AppleGrant, string, error) {
	token, err := s.receiveToken(ctx, who)
	given := s.appleGrants.Add(who.subject, who.application)

	return given, objectOf(field("idToken", token), field("authorizationCode", given.Code)), err
}

// signInWithApple signs in with an account of Apple that is linked already.
func (s serverWithProviders) signInWithApple(ctx context.Context, who identity) (*openid.AppleGrant, error) {
	given, body, err := s.useAppleButton(ctx, who)

	return given, errors.Join(err, s.client.Post(ctx, providerSessions, body).Is(http.StatusCreated))
}

// appleUser is a user whose token of Apple the core keeps. Nobody else has the same account of Apple: Apple serves all
// the checks, and ends every token of the same person.
type appleUser struct {
	identifiedUser

	atApple identity
	given   *openid.AppleGrant
}

// addAppleUser creates a user who signs in with Apple, in this application, then waits until the core has the token.
func (s serverWithProviders) addAppleUser(ctx context.Context, email, application string) (appleUser, error) {
	who := s.onApple(randomText())
	who.application = application

	added, err := s.addIdentifiedUser(ctx, email)
	linkErr := s.link(ctx, added.user, who).Is(http.StatusCreated)
	given, signInErr := s.signInWithApple(ctx, who)

	return appleUser{added, who, given}, errors.Join(err, linkErr, signInErr, hasRefreshToken(ctx, given))
}

// hasRefreshToken leaves time to a core that asks for the token in the background, then stores it.
func hasRefreshToken(ctx context.Context, given *openid.AppleGrant) error {
	return errors.Join(askUntilRight(ctx, func() error {
		_, err := given.RefreshToken()

		return err
	}), sleep(ctx, 2*time.Second))
}

func isRevoked(ctx context.Context, given *openid.AppleGrant) error {
	return askUntilRight(ctx, given.CheckRevoked)
}

// tellsAppleAboutErasedUsers refuses to erase the second user first: Apple must not hear about it.
func tellsAppleAboutErasedUsers(ctx context.Context, server serverWithProviders) error {
	first, err := server.addAppleUser(ctx, teammateEmail, appleApplication)
	second, secondErr := server.addAppleUser(ctx, thirdEmail, applePhoneApplication)

	if err = errors.Join(err, secondErr); err != nil {
		return err
	}

	return errors.Join(
		second.isNotErased(ctx),
		first.erase(ctx).Is(http.StatusNoContent), isRevoked(ctx, first.given), second.given.CheckNotRevoked(),
		second.erase(ctx).Is(http.StatusNoContent), isRevoked(ctx, second.given),
	)
}

func erasesWhileAppleIsSilent(ctx context.Context, server serverWithProviders) error {
	erased, err := server.addAppleUser(ctx, teammateEmail, appleApplication)
	if err != nil {
		return err
	}

	erased.given.StaySilent(1)

	return errors.Join(
		erased.erase(ctx).Is(http.StatusNoContent), erased.isSignedOut(ctx), erased.cannotSignIn(ctx),
		server.opensANewAccount(ctx, erased.atApple),
		askWithin(ctx, longestWaitForApple, erased.given.CheckRevoked),
	)
}

// asksForTheTokenAgain accepts a core that tries the first code again later, and a core that takes the next one.
func asksForTheTokenAgain(ctx context.Context, server serverWithProviders) error {
	who := server.onApple(randomText())
	added, err := server.addIdentifiedUser(ctx, teammateEmail)
	linkErr := server.link(ctx, added.user, who).Is(http.StatusCreated)
	first, firstBody, firstErr := server.useAppleButton(ctx, who)

	first.StaySilent(1)

	silent := server.client.Post(ctx, providerSessions, firstBody).Is(http.StatusCreated)
	next, nextErr := server.signInWithApple(ctx, who)

	if err = errors.Join(err, linkErr, firstErr, silent, nextErr); err != nil {
		return err
	}

	return errors.Join(
		askWithin(ctx, longestWaitForApple, func() error {
			_, missing := first.RefreshToken()
			_, nextMissing := next.RefreshToken()

			if missing == nil || nextMissing == nil {
				return nil
			}

			return errors.Join(missing, nextMissing)
		}),
		sleep(ctx, 2*time.Second),
		added.erase(ctx).Is(http.StatusNoContent), askUntilRight(ctx, next.CheckRevoked),
	)
}

// signsInWithARefusedCode sends a code that Apple never gave.
func signsInWithARefusedCode(ctx context.Context, server serverWithProviders) error {
	token, err := server.receiveToken(ctx, server.onApple("ada"))
	body := objectOf(field("idToken", token), field("authorizationCode", "a-code-that-apple-never-gave"))

	return errors.Join(err, server.client.Post(ctx, providerSessions, body).Is(http.StatusCreated))
}

// hidesTheTokenOfApple erases the user without a worker: the token waits in the database.
func hidesTheTokenOfApple(ctx context.Context, server serverWithProviders) error {
	var (
		added  appleUser
		secret string
	)

	if err := server.whileRuns(ctx, program.Work, func(worker *program.Server) error {
		var err, tokenErr error

		added, err = server.addAppleUser(ctx, teammateEmail, appleApplication)
		secret, tokenErr = added.given.RefreshToken()

		return errors.Join(err, tokenErr, hidesSecrets(worker.Output.Text(), []string{secret, added.given.Code}))
	}); err != nil {
		return err
	}

	kept, err := server.databaseContent()
	eraseErr := added.erase(ctx).Is(http.StatusNoContent)
	waiting, waitingErr := server.databaseContent()
	written := server.process.Output.Text()

	return errors.Join(
		err, eraseErr, waitingErr, hidesSecrets(kept+waiting+written, []string{secret}),
		hidesSecrets(written, []string{added.given.Code}),
	)
}
