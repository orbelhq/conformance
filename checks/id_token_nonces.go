package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/databases"
)

const (
	lifetimeOfNonce = 10 * time.Minute
	nonceAges       = "ages/id-token-nonces.sql"
)

// nonces checks what the core gives for the next token of a provider.
func (s *sharedProviders) nonces() []Check {
	return slices.Concat(
		[]Check{
			{Says: "gives another nonce each time, which lives 10 minutes",
				Rules: []string{"J49"}, Step: 11, Run: s.onServer(givesNewNonces)},
			{Says: "takes a nonce during 10 minutes, and not after",
				Rules: []string{"J49"}, Step: 11, Run: onProviderWitness(onPostgreSQLProject(s.endsNonces))},
			{Says: "takes a nonce once, to sign in or to link an account",
				Rules: []string{"J49"}, Step: 11, Run: s.onServer(takesANonceOnce)},
		},
		s.onEachDatabase(
			Check{Says: "opens one session when the same token arrives several times together",
				Rules: []string{"J49"}, Step: 11},
			opensOneSessionPerToken,
		),
	)
}

func givesNewNonces(ctx context.Context, server serverWithProviders) error {
	seen := map[string]bool{}

	for range 5 {
		start := time.Now()

		given, err := server.askForNonce(ctx)
		if err != nil {
			return err
		}

		lifetime := given.ExpiresAt.Sub(start)
		if (lifetime - lifetimeOfNonce).Abs() > time.Minute {
			return fmt.Errorf("a nonce lives %s, expected %s", lifetime, lifetimeOfNonce)
		}

		seen[given.Nonce] = true
	}

	if len(seen) != 5 || seen[""] {
		return fmt.Errorf("5 requests give the nonces %v", seen)
	}

	return nil
}

func (s *sharedProviders) endsNonces(ctx context.Context, own project, database *databases.Database) error {
	return s.withServer(func(ctx context.Context, server serverWithProviders) error {
		first, err := server.receiveToken(ctx, server.onGoogle("ada"))
		second, secondErr := server.receiveToken(ctx, server.onGoogle("ada"))

		return errors.Join(
			err, secondErr, server.age(ctx, database, nonceAges, 9), server.sendToken(ctx, first).Is(http.StatusCreated),
			server.age(ctx, database, nonceAges, 1), isWrongToken(server.sendToken(ctx, second)),
		)
	})(ctx, own)
}

func takesANonceOnce(ctx context.Context, server serverWithProviders) error {
	member, err := server.member().openSession(ctx)
	given, nonceErr := server.askForNonce(ctx)
	first, signErr := server.onGoogle("ada").tokenWith(given.Nonce).Sign()
	other, otherErr := server.onApple("grace").tokenWith(given.Nonce).Sign()
	toLink, linkErr := server.receiveToken(ctx, server.onGoogle("linked"))

	if err = errors.Join(err, nonceErr, signErr, otherErr, linkErr); err != nil {
		return err
	}

	return errors.Join(
		server.sendToken(ctx, first).Is(http.StatusCreated),
		isWrongToken(server.sendToken(ctx, first)), isWrongToken(server.sendToken(ctx, other)),
		isWrongToken(member.sendLink(ctx, other)),
		member.sendLink(ctx, toLink).Is(http.StatusCreated), isWrongToken(server.sendToken(ctx, toLink)),
	)
}

func opensOneSessionPerToken(ctx context.Context, server serverWithProviders) error {
	owner, err := server.openSessionAs(ctx, server.onGoogle("ada"))
	token, tokenErr := server.receiveToken(ctx, server.onGoogle("ada"))

	if err = errors.Join(err, tokenErr); err != nil {
		return err
	}

	answers := atOnce(8, func() api.Answer { return server.sendToken(ctx, token) })

	opened, err := countOf(answers, http.StatusCreated, http.StatusUnauthorized, http.StatusServiceUnavailable)
	if err == nil && opened != 1 {
		err = fmt.Errorf("the same token opened %d sessions, expected 1", opened)
	}

	return errors.Join(
		err, checkEachWithStatus(answers, http.StatusUnauthorized, isWrongToken), owner.hasSessions(ctx, 2),
	)
}
