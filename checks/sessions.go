package checks

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/program"
)

func sessionTokens() []Check {
	return slices.Concat(
		[]Check{
			{Says: "gives random tokens that hold no information", Rules: []string{"J1"}, Step: 6, Run: onAccountServer(nil, withMember(givesRandomTokens))},
			{Says: "stores neither a token nor a password, and hashes with Argon2id", Rules: []string{"J2", "J4"}, Step: 6, Run: onAccountServer(nil, withMember(storesNoToken))},
			{Says: "says that a session lasts one day", Rules: []string{"J3"}, Step: 6, Run: onAccountServer(nil, withMember(lastsDays(1)))},
			{Says: "says that a session lasts SESSION_DAYS", Rules: []string{"J3"}, Step: 6, Run: onAccountServer(program.Settings{"SESSION_DAYS": "365"}, withMember(lastsDays(365)))},
			{Says: "refuses a session that is over", Rules: []string{"J3"}, Step: 6, Run: onPostgreSQL(refusesAnExpiredSession)},
			{Says: "ends a session at once when the user signs out", Rules: []string{"J3"}, Step: 6, Run: onAccountServer(nil, withMember(signsOut))},
			{Says: "ends the oldest session after 100", Rules: []string{"J16"}, Step: 6, Run: onAccountServer(program.Settings{"SIGN_INS_PER_IP": "1000"}, withMember(endsTheOldestSession(100)))},
		},
		onEachDatabase(
			Check{Says: "ends the oldest session after SESSIONS_PER_USER", Rules: []string{"J16", "D6"}, Step: 6},
			startAccountServer(program.Settings{"SESSIONS_PER_USER": "3"}, withMember(endsTheOldestSession(3))),
		),
		onEachDatabase(
			Check{Says: "ends a session that opens while the password changes", Rules: []string{"J17", "D6"}, Step: 6},
			startAccountServer(program.Settings{"TRUSTED_PROXIES": "127.0.0.1"}, withMember(endsSessionsOpenedMeanwhile)),
		),
	)
}

func givesRandomTokens(ctx context.Context, _ accountServer, member user) error {
	again, err := member.signInAgain(ctx)
	if err != nil {
		return err
	}

	// Two random tokens never begin with the same eight characters.
	const beginning = 8
	if len(member.token) <= beginning || strings.HasPrefix(again.token, member.token[:beginning]) {
		return fmt.Errorf("the tokens of two sessions are %q and %q", member.token, again.token)
	}

	_, memberID, err := member.createNote(ctx)
	if err != nil {
		return err
	}

	text := member.token
	if decoded, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(member.token, "=")); err == nil {
		text += string(decoded)
	}

	if strings.Contains(text, memberID) || strings.Contains(text, memberEmail) {
		return fmt.Errorf("the token says who the user is: %q", text)
	}

	return nil
}

func storesNoToken(_ context.Context, server accountServer, member user) error {
	// The last changes of SQLite are in a file next to the database.
	folder := os.DirFS(server.program.Directory)

	files, err := fs.Glob(folder, databaseFile+"*")
	if err != nil {
		return err
	}

	stored := ""

	for _, file := range files {
		content, err := fs.ReadFile(folder, file)
		if err != nil {
			return err
		}

		stored += string(content)
	}

	if strings.Contains(stored, member.token) || strings.Contains(stored, member.password) {
		return errors.New("the database holds a token or a password as it is")
	}

	// 19 MiB and two passes.
	if !strings.Contains(stored, "$argon2id$v=19$m=19456,t=2,p=") {
		return errors.New("the database holds no password hashed with Argon2id, 19 MiB and two passes")
	}

	return nil
}

func lastsDays(days int) func(context.Context, accountServer, user) error {
	return func(ctx context.Context, _ accountServer, member user) error {
		var opened newSession

		if err := member.signIn(ctx).Read(http.StatusCreated, &opened); err != nil {
			return err
		}

		expected := time.Now().Add(time.Duration(days) * 24 * time.Hour)
		if math.Abs(opened.ExpiresAt.Sub(expected).Minutes()) > 1 {
			return fmt.Errorf("the session ends at %s, expected %s", opened.ExpiresAt, expected)
		}

		return nil
	}
}

func refusesAnExpiredSession(ctx context.Context, server accountServer, database *databases.Database) error {
	return withMember(func(ctx context.Context, _ accountServer, member user) error {
		return errors.Join(
			member.isSignedIn(ctx),
			server.makesOld(ctx, database, "sessions.sql"),
			member.isSignedOut(ctx),
		)
	})(ctx, server)
}

func signsOut(ctx context.Context, _ accountServer, member user) error {
	other, err := member.signInAgain(ctx)
	if err != nil {
		return err
	}

	return errors.Join(
		member.send(ctx, http.MethodDelete, currentSession, "").Is(http.StatusNoContent),
		member.isSignedOut(ctx),
		other.isSignedIn(ctx),
	)
}

func endsTheOldestSession(maximum int) func(context.Context, accountServer, user) error {
	return func(ctx context.Context, _ accountServer, oldest user) error {
		next := oldest

		for number := range maximum {
			// The oldest one still counts among the maximum.
			if err := oldest.isSignedIn(ctx); err != nil {
				return fmt.Errorf("after %d more sessions: %w", number, err)
			}

			opened, err := oldest.signInAgain(ctx)
			if err != nil {
				return err
			}

			if number == 0 {
				next = opened
			}
		}

		return errors.Join(oldest.isSignedOut(ctx), next.isSignedIn(ctx))
	}
}

// endsSessionsOpenedMeanwhile begins again when this machine was too slow to open a session before the end of the change.
func endsSessionsOpenedMeanwhile(ctx context.Context, _ accountServer, member user) error {
	const attempts = 5

	next := replacementPassword

	for number := range attempts {
		// A new address each time: the wrong passwords of the last attempt count for its own.
		opened, err := member.signInDuringChange(ctx, next, fmt.Sprintf("203.0.113.%d", number+1))
		if err != nil || opened > 0 {
			return err
		}

		member.password, next = next, member.password

		member, err = member.signInAgain(ctx)
		if err != nil {
			return err
		}
	}

	return fmt.Errorf("no session opened during %d changes of the password: this proves nothing", attempts)
}

// signInDuringChange signs in with the old password during the whole change. It gives how many sessions opened, and an
// error when one of them still works.
func (u user) signInDuringChange(ctx context.Context, next, address string) (int, error) {
	const (
		signIns = signInsPerEmail - 1
		pause   = 12 * time.Millisecond
	)

	changed := make(chan api.Answer, 1)
	delays := make(chan time.Duration, signIns)

	for number := range signIns {
		delays <- time.Duration(number) * pause
	}

	go func() { changed <- u.changePassword(ctx, next) }()

	answers := atOnce(signIns, func() api.Answer {
		time.Sleep(<-delays)

		return u.signInFrom(ctx, address)
	})

	opened, err := countOf(answers, http.StatusCreated, http.StatusUnauthorized)
	failures := []error{err, (<-changed).Is(http.StatusNoContent)}

	for _, answer := range answers {
		if answer.Is(http.StatusCreated) == nil {
			session, err := u.withTokenOf(answer)
			failures = append(failures, err, session.isSignedOut(ctx))
		}
	}

	return opened, errors.Join(failures...)
}
