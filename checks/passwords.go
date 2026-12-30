package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
)

func passwords() []Check {
	return append(commonPasswords(), []Check{
		{Says: "refuses a password that is too short or too long",
			Rules: []string{"J4"}, Step: 6, Run: onAccountServer(nil, withMember(refusesWrongLengths))},
		{Says: "refuses a common password, whatever its capital letters",
			Rules: []string{"J4"}, Step: 6, Run: onAccountServer(nil, withMember(refusesOtherCapitalLetters))},
		{Says: "ends every session of a user when the action asks for it",
			Rules: []string{"J3", "J32"}, Step: 6, Run: onAccountServer(nil, withMember(changesAPassword))},
		{Says: "ends no session when the action refuses after it asked for it",
			Rules: []string{"J3"}, Step: 6, Run: onAccountServer(nil, withMember(keepsSessionsWhenTheChangeIsRefused))},
		{Says: "verifies a password, and refuses an empty one",
			Rules: []string{"J54"}, Step: 6, Run: onAccountServer(nil, withMember(verifiesPasswords))},
		{Says: "takes as long to refuse a password when the user does not exist",
			Rules: []string{"J54", "J5"}, Step: 6, Run: onAccountServer(nil, withMember(takesAsLongForAnUnknownUser))},
		{Says: "generates random passwords that it accepts",
			Rules: []string{"J54"}, Step: 6, Run: onAccountServer(nil, withMember(generatesPasswords))},
	}...)
}

func changesAPassword(ctx context.Context, _ accountServer, member user) error {
	phone, err := member.openSession(ctx)
	if err != nil {
		return err
	}

	_, err = member.replacePassword(ctx, replacementPassword)

	return errors.Join(err, member.isSignedOut(ctx), phone.isSignedOut(ctx), member.cannotSignIn(ctx))
}

// keepsSessionsWhenTheChangeIsRefused sends the same password again: the action ends the sessions, then refuses.
func keepsSessionsWhenTheChangeIsRefused(ctx context.Context, _ accountServer, member user) error {
	phone, err := member.openSession(ctx)
	if err != nil {
		return err
	}

	return errors.Join(
		member.changePassword(ctx, member.password).RefusesWith(http.StatusConflict, "password_unchanged"),
		member.isSignedIn(ctx),
		phone.isSignedIn(ctx),
	)
}

func verifiesPasswords(ctx context.Context, _ accountServer, member user) error {
	failures := []error{member.signIn(ctx).Is(http.StatusCreated)}

	for _, wrong := range []string{"", member.password + " ", strings.ToUpper(member.password)} {
		mistaken := member
		mistaken.password = wrong
		failures = append(failures, mistaken.cannotSignIn(ctx))
	}

	nobody := user{client: member.client, email: "unknown@example.com"}

	return errors.Join(append(failures, nobody.cannotSignIn(ctx))...)
}

func takesAsLongForAnUnknownUser(ctx context.Context, server accountServer, _ user) error {
	return checkSameDuration(
		func() error { return server.userWithWrongPassword(memberEmail).cannotSignIn(ctx) },
		func() error { return server.userWithWrongPassword("unknown@example.com").cannotSignIn(ctx) },
	)
}

// checkSameDuration does one work and the other in turn. It compares the two times of each turn, because a busy machine
// slows both, then takes the middle turn, because it can also change during one.
func checkSameDuration(one, other func() error) error {
	const turns = signInsPerEmailAndAddress - 1

	ratios := make([]float64, 0, turns)

	for range turns {
		timeOfOne, err := timeOf(one)
		if err != nil {
			return err
		}

		timeOfOther, err := timeOf(other)
		if err != nil {
			return err
		}

		ratios = append(ratios, float64(timeOfOne)/float64(timeOfOther))
	}

	slices.Sort(ratios)

	// Without the hash of a password, an answer is ten times faster.
	if middle := ratios[turns/2]; middle > 3 || middle < 1.0/3 {
		return fmt.Errorf("the first answer takes %.1f times longer than the second one: %.1f", middle, ratios)
	}

	return nil
}

func timeOf(work func() error) (time.Duration, error) {
	start := time.Now()
	err := work()

	return time.Since(start), err
}

func generatesPasswords(ctx context.Context, server accountServer, member user) error {
	const passwords = 3

	seen := map[string]bool{}

	for range passwords {
		var generated struct {
			Password string `json:"password"`
		}

		err := server.client.Post(ctx, "/v1/generated-passwords", "").Read(http.StatusOK, &generated)
		if err != nil {
			return err
		}

		if seen[generated.Password] {
			return fmt.Errorf("the password %q was generated twice", generated.Password)
		}

		seen[generated.Password] = true

		member, err = member.replacePassword(ctx, generated.Password)
		if err != nil {
			return err
		}
	}

	return nil
}
