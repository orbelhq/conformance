package checks

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/program"
)

func sessionTokens() []Check {
	return slices.Concat(
		[]Check{
			{Says: "gives random tokens of 256 bits that hold no information",
				Rules: []string{"J1"}, Step: 6, Run: onAccountServer(nil, withMember(givesRandomTokens))},
			{Says: "stores neither a token nor a password, and hashes with Argon2id",
				Rules: []string{"J2", "J4"}, Step: 6, Run: onAccountServer(nil, withMember(storesNoToken))},
			{Says: "says that a session lasts one day",
				Rules: []string{"J3"}, Step: 6, Run: onAccountServer(nil, withMember(lastsDays(1)))},
			{Says: "says that a session lasts SESSION_DAYS",
				Rules: []string{"J3"}, Step: 6,
				Run: onAccountServer(program.Settings{"SESSION_DAYS": "365"}, withMember(lastsDays(365)))},
			{Says: "refuses a session that is over",
				Rules: []string{"J3"}, Step: 6, Run: onPostgreSQLAccountServer(refusesAnExpiredSession)},
			{Says: "ends a session at once when the user signs out",
				Rules: []string{"J3"}, Step: 6, Run: onAccountServer(nil, withMember(signsOut))},
			{Says: "ends the oldest session after 100",
				Rules: []string{"J16"}, Step: 6,
				Run: onAccountServer(program.Settings{"TRUSTED_PROXIES": "127.0.0.1"}, withMember(endsTheOldestSession(100)))},
		},
		onEachDatabaseWithAccounts(
			Check{Says: "ends the oldest session after SESSIONS_PER_USER", Rules: []string{"J16", "D6"}, Step: 6},
			withAccountServer(
				program.Settings{"SESSIONS_PER_USER": "3", "TRUSTED_PROXIES": "127.0.0.1"},
				withMember(endsTheOldestSession(3)),
			),
		),
	)
}

func givesRandomTokens(ctx context.Context, _ accountServer, member user) error {
	again, err := member.openSession(ctx)
	if err != nil {
		return err
	}

	// Two random tokens never begin with the same eight characters.
	const beginning = 8
	if !canHold256Bits(member.token) || !canHold256Bits(again.token) ||
		strings.HasPrefix(again.token, member.token[:beginning]) {
		return fmt.Errorf("the tokens of two sessions are %q and %q", member.token, again.token)
	}

	_, memberID, err := member.createNote(ctx)
	if err != nil {
		return err
	}

	return saysNothingOf(member, memberID)
}

// canHold256Bits counts 4 bits for a character of a token in hexadecimal, and 6 for another one.
func canHold256Bits(token string) bool {
	if _, err := hex.DecodeString(token); err == nil {
		return len(token) >= 64
	}

	return len(token) >= 43
}

func saysNothingOf(member user, memberID string) error {
	digits := strings.ReplaceAll(memberID, "-", "")

	identifier, err := hex.DecodeString(digits)
	if err != nil {
		return fmt.Errorf("the identifier %q is not a UUID: %w", memberID, err)
	}

	text := strings.Join(append(decodedParts(member.token), member.token), "\n")
	for _, information := range []string{memberID, digits, string(identifier), member.email} {
		if strings.Contains(text, information) {
			return fmt.Errorf("the token says who the user is: %q", text)
		}
	}

	return nil
}

// decodedParts reads as base64 each part of a token, such as the three of a JSON Web Token.
func decodedParts(token string) []string {
	var parts []string

	for part := range strings.SplitSeq(token, ".") {
		if decoded, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(part, "=")); err == nil {
			parts = append(parts, string(decoded))
		}
	}

	return parts
}

// readableForms gives the token as it is, and as its bytes.
func readableForms(token string) []string {
	readable := []string{token}
	for _, decoded := range decodedParts(token) {
		readable = append(readable, decoded, hex.EncodeToString([]byte(decoded)))
	}

	if decoded, err := hex.DecodeString(token); err == nil {
		readable = append(readable, string(decoded))
	}

	return readable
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

	readable := append(readableForms(member.token), member.password)
	if slices.ContainsFunc(readable, func(secret string) bool { return strings.Contains(stored, secret) }) {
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
			server.expireSessions(ctx, database),
			member.isSignedOut(ctx),
		)
	})(ctx, server)
}

func signsOut(ctx context.Context, _ accountServer, member user) error {
	other, err := member.openSession(ctx)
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

			// Each address stays under its own limit of sign ins.
			address := fmt.Sprintf("203.0.113.%d", 1+number/(signInsPerEmailAndAddress-1))

			opened, err := oldest.withTokenOf(oldest.signInFrom(ctx, address))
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
