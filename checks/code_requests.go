package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

const (
	codesPerContactAndAddress = 10
	codesPerEmail             = 50

	invitedEmail = "invited@example.com"
)

func codeRequests() []Check {
	behindAProxy := program.Settings{"TRUSTED_PROXIES": "127.0.0.1"}
	forTwelve := program.Settings{"TRUSTED_PROXIES": "127.0.0.1", "OTPS_PER_IP": "12"}

	return []Check{
		{Says: "says when a code ends, 10 minutes after the request",
			Rules: []string{"J23"}, Step: 11, Run: onAuthServer(nil, saysWhenACodeEnds)},
		{Says: "answers the same for an email that nobody has, and sends nothing to it",
			Rules: []string{"J26"}, Step: 11, Run: onAuthServer(nil, sendsNothingToAStranger)},
		{Says: "takes as long to answer a request for a code when nobody has this email",
			Rules: []string{"J26"}, Step: 11, Run: onAuthServer(behindAProxy, takesAsLongForAStranger)},
		{Says: "takes as long to refuse a password when the user has none yet",
			Rules: []string{"J26"}, Step: 11, Run: onAuthServer(nil, takesAsLongForAnInvitedUser)},
		{Says: "lets one address ask 10 codes for one email in an hour",
			Rules: []string{"J27"}, Step: 11, Run: onAuthServer(behindAProxy, limitsTheCodesOfAnEmailAndAddress)},
		{Says: "sends 50 codes to one email in an hour",
			Rules: []string{"J27"}, Step: 11, Run: onAuthServer(behindAProxy, limitsTheCodesOfAnEmail)},
		{Says: "lets one address ask 30 codes in 15 minutes",
			Rules: []string{"J27"}, Step: 11, Run: onAuthServer(behindAProxy, limitsTheCodesOfAnAddress(30))},
		{Says: "lets one address ask OTPS_PER_IP codes in 15 minutes",
			Rules: []string{"J27"}, Step: 11, Run: onAuthServer(forTwelve, limitsTheCodesOfAnAddress(12))},
	}
}

func saysWhenACodeEnds(ctx context.Context, server authServer) error {
	const margin = 5 * time.Second

	return onEachRequestOfCode(func(path string) error {
		var request codeRequest

		asked := time.Now()
		answer := server.askForCode(ctx, path, memberEmail)

		if err := answer.Read(http.StatusAccepted, &request); err != nil {
			return err
		}

		lifetime := request.ExpiresAt.Sub(asked)
		if request.ID == "" || lifetime < lifetimeOfCode-margin || lifetime > lifetimeOfCode+margin {
			return answer.Wrong("expected an id, and an end after %s; it comes after %s", lifetimeOfCode, lifetime)
		}

		return nil
	})
}

// onEachRequestOfCode runs a check with each address that sends a code to a person who is not signed in.
func onEachRequestOfCode(run func(path string) error) error {
	return checkEach(map[string]string{"to sign in": otps, "for a new password": forgotPasswords}, run)
}

func sendsNothingToAStranger(ctx context.Context, server authServer) error {
	err := onEachRequestOfCode(func(path string) error {
		var request codeRequest

		answer := server.askForCode(ctx, path, unknownEmail)
		if err := answer.Read(http.StatusAccepted, &request); err != nil {
			return err
		}

		known, err := server.receiveCode(ctx, path)
		if err != nil {
			return err
		}

		if len(request.ID) != len(known.requestID) || request.ExpiresAt.IsZero() {
			return answer.Wrong("the id does not look like %q, or the end is absent", known.requestID)
		}

		stranger := receivedCode{requestID: request.ID, digits: known.digits}
		if path == forgotPasswords {
			return refusesAlike(
				server.resetPassword(ctx, stranger),
				server.resetPassword(ctx, known.wrong()),
			)
		}

		return refusesAlike(server.signInWith(ctx, stranger), server.signInWith(ctx, known.wrong()))
	})

	return errors.Join(err, sleep(ctx, quietTime), checkCount("for nobody", len(server.triesFor(unknownEmail)), 0))
}

func refusesAlike(stranger, known api.Answer) error {
	if err := errors.Join(isWrongCode(stranger), isWrongCode(known)); err != nil {
		return err
	}

	if stranger.Body != known.Body {
		return stranger.Wrong("the refusal is not the one of an account that exists: %s", known.Body)
	}

	return nil
}

func takesAsLongForAStranger(ctx context.Context, server authServer) error {
	checkSameDurationAt := func(path, address string) error {
		return checkSameDuration(
			func() error { return server.askForCodeFrom(ctx, address, path, memberEmail).Is(http.StatusAccepted) },
			func() error { return server.askForCodeFrom(ctx, address, path, unknownEmail).Is(http.StatusAccepted) },
		)
	}

	return errors.Join(checkSameDurationAt(otps, oneAddress), checkSameDurationAt(forgotPasswords, otherAddress))
}

func takesAsLongForAnInvitedUser(ctx context.Context, server authServer) error {
	if err := server.createUser(ctx, field("email", invitedEmail)); err != nil {
		return err
	}

	return checkSameDuration(
		func() error { return server.userWithPassword(memberEmail, wrongPassword).cannotSignIn(ctx) },
		func() error { return server.userWithPassword(invitedEmail, wrongPassword).cannotSignIn(ctx) },
	)
}

func (s authServer) askForCodeFrom(ctx context.Context, address, path, email string) api.Answer {
	request := api.Request{Method: http.MethodPost, Path: path, Body: objectOf(field("email", email))}

	return addressedCaller{s.client, address}.send(ctx, request)
}

func limitsTheCodesOfAnEmailAndAddress(ctx context.Context, server authServer) error {
	return errors.Join(
		server.limitsTheCodesOf(ctx, memberEmail, oneAddress), server.limitsTheCodesOf(ctx, unknownEmail, otherAddress),
	)
}

// limitsTheCodesOf counts the codes of the two uses together.
func (s authServer) limitsTheCodesOf(ctx context.Context, email, address string) error {
	var failures []error
	for range codesPerContactAndAddress / 2 {
		failures = append(
			failures,
			s.askForCodeFrom(ctx, address, otps, email).Is(http.StatusAccepted),
			s.askForCodeFrom(ctx, address, forgotPasswords, email).Is(http.StatusAccepted),
		)
	}

	return errors.Join(append(
		failures,
		isRateLimitedFor(s.askForCodeFrom(ctx, address, otps, email), time.Hour),
		isRateLimitedFor(s.askForCodeFrom(ctx, address, forgotPasswords, email), time.Hour),
		s.askForCodeFrom(ctx, address, otps, teammateEmail).Is(http.StatusAccepted),
		s.askForCodeFrom(ctx, "198.51.100.3", otps, email).Is(http.StatusAccepted),
	)...)
}

func limitsTheCodesOfAnEmail(ctx context.Context, server authServer) error {
	var failures []error

	for number := range codesPerEmail {
		address := fmt.Sprintf("203.0.113.%d", 1+number/codesPerContactAndAddress)
		failures = append(failures, server.askForCodeFrom(ctx, address, otps, memberEmail).Is(http.StatusAccepted))
	}

	return errors.Join(append(
		failures,
		isRateLimitedFor(server.askForCodeFrom(ctx, oneAddress, otps, memberEmail), time.Hour),
		server.askForCodeFrom(ctx, oneAddress, otps, teammateEmail).Is(http.StatusAccepted),
		server.sentExactly(ctx, codesPerEmail, memberEmail),
	)...)
}

func (s serverWithMail) sentExactly(ctx context.Context, count int, email string) error {
	_, err := s.waitForTries(ctx, count, email)

	return errors.Join(err, sleep(ctx, quietTime), checkCount("for "+email, len(s.triesFor(email)), count))
}

func limitsTheCodesOfAnAddress(maximum int) func(context.Context, authServer) error {
	return func(ctx context.Context, server authServer) error {
		var failures []error

		for number := range maximum {
			email := fmt.Sprintf("unknown-%d@example.com", number)
			failures = append(failures, server.askForCodeFrom(ctx, oneAddress, otps, email).Is(http.StatusAccepted))
		}

		return errors.Join(append(
			failures,
			isRateLimitedFor(server.askForCodeFrom(ctx, oneAddress, otps, memberEmail), 15*time.Minute),
			server.askForCodeFrom(ctx, otherAddress, otps, memberEmail).Is(http.StatusAccepted),
		)...)
	}
}
