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
	return []Check{
		{Says: "ends every session of a user when the action asks for it",
			Rules: []string{"J3", "J32"}, Step: 6, Run: onAccountServer(nil, withMember(changesAPassword))},
		{Says: "ends no session when the action refuses after it asked for it",
			Rules: []string{"J3"}, Step: 6, Run: onAccountServer(nil, withMember(keepsSessionsWhenTheChangeIsRefused))},
		{Says: "refuses a password that is too short, too long or well known",
			Rules: []string{"J4"}, Step: 6, Run: onAccountServer(nil, withMember(refusesWeakPasswords))},
		{Says: "verifies a password, and refuses an empty one",
			Rules: []string{"J54"}, Step: 6, Run: onAccountServer(nil, withMember(verifiesPasswords))},
		{Says: "takes as long to refuse a password when the user does not exist",
			Rules: []string{"J54", "J5"}, Step: 6, Run: onAccountServer(nil, withMember(takesAsLongForAnUnknownUser))},
		{Says: "generates random passwords that it accepts",
			Rules: []string{"J54"}, Step: 6, Run: onAccountServer(nil, withMember(generatesPasswords))},
	}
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

// takesAsLongForAnUnknownUser asks in turn for a user and for nobody, so a busy machine slows both. It compares the
// shortest answers, because the machine only makes an answer longer.
func takesAsLongForAnUnknownUser(ctx context.Context, server accountServer, _ user) error {
	const tries = signInsPerEmailAndAddress - 1

	var known, unknown []time.Duration

	for range tries {
		knownTime, err := server.timeOfRefusal(ctx, memberEmail)
		if err != nil {
			return err
		}

		unknownTime, err := server.timeOfRefusal(ctx, "unknown@example.com")
		if err != nil {
			return err
		}

		known, unknown = append(known, knownTime), append(unknown, unknownTime)
	}

	// Without the hash of a password, an answer is ten times faster.
	forUser, forNobody := slices.Min(known), slices.Min(unknown)
	if forNobody < forUser/3 || forUser < forNobody/3 {
		return fmt.Errorf("a refusal takes %s for a user, and %s for nobody", forUser, forNobody)
	}

	return nil
}

func (s accountServer) timeOfRefusal(ctx context.Context, email string) (time.Duration, error) {
	start := time.Now()
	err := s.userWithWrongPassword(email).cannotSignIn(ctx)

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

func refusesWeakPasswords(ctx context.Context, _ accountServer, member user) error {
	const shortest, longest = 12, 128

	// The last four are in the list of the 100,000 most used passwords of the NCSC.
	weak := []string{
		"",
		strings.Repeat("é", shortest-1),
		strings.Repeat("é", longest+1),
		"1q2w3e4r5t6y",
		"qwerty123456",
		"123456654321",
		"blackpanther",
	}

	failures := make([]error, 0, len(weak))
	for _, password := range weak {
		failures = append(
			failures,
			member.changePassword(ctx, password).RefusesWith(http.StatusUnprocessableEntity, "weak_password"),
		)
	}

	for _, length := range []int{shortest, longest} {
		changed, err := member.replacePassword(ctx, string([]rune(strings.Repeat("ab7é", length))[:length]))
		failures = append(failures, err)
		member = changed
	}

	return errors.Join(failures...)
}
