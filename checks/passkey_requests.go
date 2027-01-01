package checks

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/webauthn"
)

const (
	lifetimeOfPasskeyRequest = 5 * time.Minute
	sizeOfChallenge          = 32
	// signaturesTogether stays under the tries that J5 gives to one value from one address.
	signaturesTogether = signInsPerEmailAndAddress - 1
)

// passkeyRequests checks what a passkey is asked to sign.
func passkeyRequests() []Check {
	return slices.Concat(
		onEachDatabaseWithPasskeys(
			Check{Says: "opens one session when the same signature of a passkey arrives several times together",
				Rules: []string{"J47"}, Step: 11},
			takesASignatureOnce,
		),
		[]Check{
			{Says: "gives 32 random bytes to sign, for 5 minutes, and names no passkey to a stranger",
				Rules: []string{"J47"}, Step: 11, Run: onPasskeyServer(givesRandomChallenges)},
			{Says: "takes the answer to a request once, even when it is wrong",
				Rules: []string{"J47"}, Step: 11, Run: onPasskeyServer(takesAnAnswerOnce)},
			{Says: "keeps the request of a new passkey for the user who asked, and never signs in with it",
				Rules: []string{"J47"}, Step: 11, Run: onPasskeyServer(keepsARequestForItsUse)},
			{Says: "accepts the signature of a passkey up to 5 minutes after the request, and not later",
				Rules: []string{"J47"}, Step: 11, Run: onPasskeyWitness(onPostgreSQLProject(refusesOldPasskeyRequests))},
		},
	)
}

func takesASignatureOnce(ctx context.Context, server authServer) error {
	member, passkey, err := server.addPasskey(ctx)
	request, requestErr := server.requestPasskeySignIn(ctx)

	if err = errors.Join(err, requestErr); err != nil {
		return err
	}

	credential, err := passkey.Sign(request.read.SignIn())
	if err != nil {
		return err
	}

	answers := atOnce(signaturesTogether, func() api.Answer { return server.sendSignature(ctx, request, credential) })

	opened, err := countOf(answers, http.StatusCreated, http.StatusUnauthorized, http.StatusServiceUnavailable)
	if err == nil && opened != 1 {
		err = fmt.Errorf("the same signature opened %d sessions, expected 1", opened)
	}

	return errors.Join(
		err, checkEachWithStatus(answers, http.StatusUnauthorized, isWrongPasskey), member.hasSessions(ctx, 2),
	)
}

func givesRandomChallenges(ctx context.Context, server authServer) error {
	member, _, err := server.addPasskey(ctx)
	if err != nil {
		return err
	}

	seen := map[string]bool{}

	for range 3 {
		start := time.Now()
		toSignIn, signInErr := server.requestPasskeySignIn(ctx)
		toAdd, addErr := member.requestNewPasskey(ctx)

		if requestErr := errors.Join(signInErr, addErr); requestErr != nil {
			return requestErr
		}

		if len(toSignIn.read.AllowedPasskeys) != 0 {
			return fmt.Errorf("the request of a stranger names %d passkeys", len(toSignIn.read.AllowedPasskeys))
		}

		err = errors.Join(err, toSignIn.isRightSince(start), toAdd.isRightSince(start))
		seen[toSignIn.read.Challenge], seen[toAdd.read.Challenge] = true, true
	}

	if err == nil && len(seen) != 6 {
		err = fmt.Errorf("6 requests have %d different challenges", len(seen))
	}

	return err
}

func (r passkeyRequest) isRightSince(start time.Time) error {
	challenge, err := base64.RawURLEncoding.DecodeString(r.read.Challenge)
	if err != nil {
		return fmt.Errorf("the challenge %q: %w", r.read.Challenge, err)
	}

	lifetime := r.ExpiresAt.Sub(start)
	if len(challenge) != sizeOfChallenge || (lifetime-lifetimeOfPasskeyRequest).Abs() > time.Minute {
		return fmt.Errorf("the challenge has %d bytes, and ends after %s", len(challenge), lifetime)
	}

	return nil
}

func takesAnAnswerOnce(ctx context.Context, server authServer) error {
	member, passkey, err := server.addPasskey(ctx)
	if err != nil {
		return err
	}

	request, err := server.requestPasskeySignIn(ctx)
	forged, forgeErr := passkey.Forge()

	if err = errors.Join(err, forgeErr); err != nil {
		return err
	}

	wrong, right := server.signRequest(ctx, forged, request), server.signRequest(ctx, passkey, request)

	request, err = server.requestPasskeySignIn(ctx)
	if err != nil {
		return err
	}

	return errors.Join(
		refusesPasskeysAlike(wrong, right),
		server.signRequest(ctx, passkey, request).Is(http.StatusCreated),
		isWrongPasskey(server.signRequest(ctx, passkey, request)),
		member.addsOnceByRequest(ctx),
	)
}

// addsOnceByRequest answers twice to two requests: the first answer is wrong, then it is right.
func (u user) addsOnceByRequest(ctx context.Context) error {
	request, ceremony, err := u.prepareNewPasskey(ctx)
	if err != nil {
		return err
	}

	wrong := ceremony
	wrong.Origin = siteOutsideTheDomain

	err = refusesPasskeysAlike(u.createPasskey(ctx, request, wrong), u.createPasskey(ctx, request, ceremony))

	request, ceremony, requestErr := u.prepareNewPasskey(ctx)
	if err = errors.Join(err, requestErr); err != nil {
		return err
	}

	return errors.Join(
		u.createPasskey(ctx, request, ceremony).Is(http.StatusCreated),
		isWrongPasskey(u.createPasskey(ctx, request, ceremony)),
	)
}

func (u user) createPasskey(ctx context.Context, request passkeyRequest, ceremony webauthn.Ceremony) api.Answer {
	passkey, err := webauthn.New()
	if err != nil {
		return api.Failed(err)
	}

	return u.answerWith(ctx, passkey, request, ceremony)
}

func keepsARequestForItsUse(ctx context.Context, server authServer) error {
	member, passkey, err := server.addPasskey(ctx)
	teammate, teammateErr := server.addTeammate(ctx)
	forTeammate, ofTeammate, requestErr := teammate.prepareNewPasskey(ctx)
	forMember, memberErr := member.requestNewPasskey(ctx)
	forAnybody, signInErr := server.requestPasskeySignIn(ctx)

	if err = errors.Join(err, teammateErr, requestErr, memberErr, signInErr); err != nil {
		return err
	}

	// The passkey signs each time as if the request was the right one.
	toSignIn := forAnybody.read.SignIn()
	toSignIn.Challenge = forMember.read.Challenge
	signature, err := passkey.Sign(toSignIn)
	toAdd := ofTeammate
	toAdd.Challenge = forAnybody.read.Challenge

	return errors.Join(
		err,
		isWrongPasskey(member.createPasskey(ctx, forTeammate, ofTeammate)),
		isWrongPasskey(server.sendSignature(ctx, forMember, signature)),
		isWrongPasskey(member.createPasskey(ctx, forAnybody, toAdd)),
	)
}

func refusesOldPasskeyRequests(ctx context.Context, own project, database *databases.Database) error {
	return withAuthServer(passkeySettings(), func(ctx context.Context, server authServer) error {
		const minutes = int(lifetimeOfPasskeyRequest / time.Minute)

		member, passkey, err := server.addPasskey(ctx)
		if err != nil {
			return err
		}

		answerAfter := func(minutes int) (signedIn, added api.Answer) {
			toSignIn, signInErr := server.requestPasskeySignIn(ctx)
			toAdd, ceremony, addErr := member.prepareNewPasskey(ctx)
			ageErr := server.age(ctx, database, "ages/passkey-challenges.sql", minutes)

			if err := errors.Join(signInErr, addErr, ageErr); err != nil {
				return api.Failed(err), api.Failed(err)
			}

			return server.signRequest(ctx, passkey, toSignIn), member.createPasskey(ctx, toAdd, ceremony)
		}

		signedIn, added := answerAfter(minutes - 1)
		lateSignIn, lateAddition := answerAfter(minutes)

		return errors.Join(
			signedIn.Is(http.StatusCreated), added.Is(http.StatusCreated),
			isWrongPasskey(lateAddition), refusesPasskeysAlike(server.signInOutsideTheDomain(ctx, passkey), lateSignIn),
		)
	})(ctx, own)
}
