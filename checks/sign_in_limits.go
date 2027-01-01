package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

const (
	// signInsPerEmailAndAddress is how often one address can try the password of one email in 15 minutes.
	signInsPerEmailAndAddress = 10
	// wrongPasswordsPerDay is for one account, from every address together.
	wrongPasswordsPerDay = 100

	oneAddress   = "198.51.100.1"
	otherAddress = "198.51.100.2"
)

func signInLimits() []Check {
	behindAProxy := program.Settings{"TRUSTED_PROXIES": "127.0.0.1"}
	forTwelve := program.Settings{"TRUSTED_PROXIES": "127.0.0.1", "SIGN_INS_PER_IP": "12"}

	return slices.Concat(
		[]Check{
			{Says: "lets one address try 10 passwords on one email in 15 minutes",
				Rules: []string{"J5", "H22"}, Step: 6, Run: onAccountServer(behindAProxy, withMember(limitsOneEmail))},
			{Says: "counts the 15 minutes from the first try",
				Rules: []string{"J5", "H22"}, Step: 6, Run: onAccountServer(behindAProxy, withMember(countsFromTheFirstTry))},
			{Says: "counts the passwords that are tried at the same moment",
				Rules: []string{"J5"}, Step: 6, Run: onAccountServer(behindAProxy, withMember(countsTriesAtOnce))},
			{Says: "lets one address try 100 passwords in 15 minutes",
				Rules: []string{"J5"}, Step: 6, Run: onAccountServer(behindAProxy, limitsOneAddress(100))},
			{Says: "lets one address try SIGN_INS_PER_IP passwords in 15 minutes",
				Rules: []string{"J5"}, Step: 6, Run: onAccountServer(forTwelve, limitsOneAddress(12))},
			{Says: "never says that an account exists",
				Rules: []string{"J5"}, Step: 6, Run: onAccountServer(behindAProxy, withMember(hidesUnknownEmails))},
		},
		onEachDatabaseWithAccounts(
			Check{Says: "protects an account after 100 wrong passwords, and lets its user in from a known address",
				Rules: []string{"J5", "D6"}, Step: 6},
			withAccountServer(behindAProxy, withMember(protectsAnAccount)),
		),
	)
}

func limitsOneEmail(ctx context.Context, server accountServer, member user) error {
	failures := make([]error, 0, signInsPerEmailAndAddress)
	for range signInsPerEmailAndAddress {
		failures = append(
			failures,
			hasWrongCredentials(server.userWithWrongPassword(memberEmail).signInFrom(ctx, oneAddress)),
		)
	}

	return errors.Join(append(
		failures,
		// The right password is refused too: otherwise the answer would say that it is the right one.
		isRateLimited(member.signInFrom(ctx, oneAddress)),
		hasWrongCredentials(server.userWithWrongPassword(teammateEmail).signInFrom(ctx, oneAddress)),
		member.signInFrom(ctx, otherAddress).Is(http.StatusCreated),
	)...)
}

// countsFromTheFirstTry waits before the last try: a core that begins the 15 minutes again at each try asks for all of
// them.
func countsFromTheFirstTry(ctx context.Context, server accountServer, member user) error {
	const pause = 5 * time.Second

	var failures []error
	for range signInsPerEmailAndAddress {
		failures = append(
			failures,
			hasWrongCredentials(server.userWithWrongPassword(memberEmail).signInFrom(ctx, oneAddress)),
		)
	}

	time.Sleep(pause)

	return errors.Join(append(failures, isRateLimitedFor(member.signInFrom(ctx, oneAddress), 15*time.Minute-pause))...)
}

func countsTriesAtOnce(ctx context.Context, server accountServer, _ user) error {
	attacker := server.userWithWrongPassword(memberEmail)
	answers := atOnce(4*signInsPerEmailAndAddress, func() api.Answer { return attacker.signInFrom(ctx, oneAddress) })

	// Too many passwords to hash at the same moment can also answer 503.
	compared, err := countOf(answers, http.StatusUnauthorized, http.StatusTooManyRequests, http.StatusServiceUnavailable)
	if compared == 0 || compared > signInsPerEmailAndAddress {
		err = errors.Join(
			err,
			fmt.Errorf("%d passwords were compared, expected 1 to %d", compared, signInsPerEmailAndAddress),
		)
	}

	return errors.Join(err, checkEachWithStatus(answers, http.StatusTooManyRequests, isRateLimited))
}

func limitsOneAddress(maximum int) func(context.Context, accountServer) error {
	return func(ctx context.Context, server accountServer) error {
		failures := make([]error, 0, maximum)

		for number := range maximum {
			email := fmt.Sprintf("unknown-%d@example.com", number)
			failures = append(failures, hasWrongCredentials(server.userWithWrongPassword(email).signInFrom(ctx, oneAddress)))
		}

		return errors.Join(append(
			failures,
			isRateLimited(server.userWithWrongPassword(memberEmail).signInFrom(ctx, oneAddress)),
			hasWrongCredentials(server.userWithWrongPassword(memberEmail).signInFrom(ctx, otherAddress)),
		)...)
	}
}

func protectsAnAccount(ctx context.Context, server accountServer, member user) error {
	return errors.Join(
		member.signInFrom(ctx, oneAddress).Is(http.StatusCreated),
		server.sendWrongPasswords(ctx, memberEmail),
		isProtected(member.signInFrom(ctx, otherAddress)),
		member.signInFrom(ctx, oneAddress).Is(http.StatusCreated),
		// The count of the day does not begin again because the user signed in.
		isProtected(server.userWithWrongPassword(memberEmail).signInFrom(ctx, otherAddress)),
	)
}

// sendWrongPasswords sends as many as an account accepts in a day, from addresses that stay under their own limit.
func (s accountServer) sendWrongPasswords(ctx context.Context, email string) error {
	failures := make([]error, 0, wrongPasswordsPerDay)

	for number := range wrongPasswordsPerDay {
		address := fmt.Sprintf("203.0.113.%d", 1+number/(signInsPerEmailAndAddress-1))
		failures = append(failures, hasWrongCredentials(s.userWithWrongPassword(email).signInFrom(ctx, address)))
	}

	return errors.Join(failures...)
}

func hidesUnknownEmails(ctx context.Context, server accountServer, _ user) error {
	known := server.userWithWrongPassword(memberEmail).signInFrom(ctx, oneAddress)
	unknown := server.userWithWrongPassword("unknown@example.com").signInFrom(ctx, oneAddress)

	if err := errors.Join(hasWrongCredentials(known), hasWrongCredentials(unknown)); err != nil {
		return err
	}

	if known.Body != unknown.Body {
		return unknown.Wrong("the answer is not the one of an account that exists: %s", known.Body)
	}

	const protected = "protected@example.com"

	return errors.Join(
		server.sendWrongPasswords(ctx, protected),
		isProtected(server.userWithWrongPassword(protected).signInFrom(ctx, otherAddress)),
	)
}

func isRateLimited(answer api.Answer) error {
	return refusesWithRetryAfter(answer, "too_many_requests")
}

// isRateLimitedFor wants a Retry-After of this time, or a little less: the count began with the first try of a check.
func isRateLimitedFor(answer api.Answer, most time.Duration) error {
	const longestCheck = 2 * time.Minute

	if err := isRateLimited(answer); err != nil {
		return err
	}

	seconds, err := strconv.Atoi(answer.Headers.Get("Retry-After"))
	if err != nil {
		return answer.Wrong("Retry-After is not a number of seconds: %v", err)
	}

	// The core can round to the next second.
	wait := time.Duration(seconds) * time.Second
	if wait > most+time.Second || wait < most-longestCheck {
		return answer.Wrong("Retry-After is %s, expected a little less than %s", wait, most)
	}

	return nil
}

func isProtected(answer api.Answer) error {
	return refusesWithRetryAfter(answer, "account_protected")
}

func refusesWithRetryAfter(answer api.Answer, code string) error {
	if err := answer.RefusesWith(http.StatusTooManyRequests, code); err != nil {
		return err
	}

	if answer.Headers.Get("Retry-After") == "" {
		return answer.Wrong("Retry-After is absent")
	}

	return nil
}
