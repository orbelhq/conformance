package checks

import (
	"context"
	"errors"
	"net/http"
)

func (s *sharedProviders) linksWithMFA() []Check {
	return []Check{
		{Says: "asks for the second proof after Google and after Apple, which count as one proof",
			Rules: []string{"J31"}, Step: 11, Run: onWitnessIn("auth/google-with-mfa",
				onSQLiteProject(s.withServer(asksForTheAppAfterGoogleAndApple)))},
		{Says: "opens no session without a second proof to somebody who comes for the first time with Google or Apple",
			Rules: []string{"J31"}, Step: 11, Run: onWitnessIn("auth/google-with-mfa",
				onSQLiteProject(s.withServer(asksNewcomersForAnApp)))},
		{Says: "refuses to start when the MFA exempts the sign in with Google or Apple",
			Rules: []string{"J31"}, Step: 11, Run: onAuthWitness(refusesToTrustGoogleForMFA)},
	}
}

func asksForTheAppAfterGoogleAndApple(ctx context.Context, server serverWithProviders) error {
	member, err := server.addAppOfMember(ctx)
	if err != nil {
		return err
	}

	failures := []error{member.hasSessions(ctx, 1)}

	for number, who := range []identity{server.onGoogle("ada"), server.onApple("ada")} {
		linkErr := server.link(ctx, member.user, who).Is(http.StatusCreated)
		waiting, signInErr := readWaitingSignIn(server.signInAs(ctx, who), "totp")

		if err = errors.Join(linkErr, signInErr); err != nil {
			return err
		}

		opened, openErr := member.withTokenOf(server.giveSecondProof(ctx, waiting, member.app.RecoveryCodes[number]))
		failures = append(failures, openErr, opened.isSignedIn(ctx), opened.hasSessions(ctx, 2+number))
	}

	return errors.Join(failures...)
}

func refusesToTrustGoogleForMFA(ctx context.Context, witness Witness) error {
	settings, err := providerStartSettings()
	refusal := startRefusal{settings, []string{"SignInWithIdToken"}}

	return errors.Join(err, refusal.check(ctx, faultyWitness(witness, "mfa-exemption-for-google")))
}

func asksNewcomersForAnApp(ctx context.Context, server serverWithProviders) error {
	_, googleErr := readWaitingSignIn(server.signInAs(ctx, server.onGoogle("ada")), "totp_enrollment")
	_, appleErr := readWaitingSignIn(server.signInAs(ctx, server.onApple("ada")), "totp_enrollment")

	return errors.Join(googleErr, appleErr)
}
