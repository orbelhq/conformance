package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/program"
)

func redisSessions() []Check {
	like := func(says string, run func(context.Context, accountServer, user) error) Check {
		return Check{
			Says: says + ", with the sessions in Redis", Rules: []string{"J12"}, Step: 7,
			Run: onRedisSessions(func(ctx context.Context, server accountServer, _ proxiedStore) error {
				return withMember(run)(ctx, server)
			}),
		}
	}

	return []Check{
		like("shows the sessions of a user", showsSessions),
		like("ends one session of the user, and never the one of somebody else", endsOneSession),
		like("ends a session at once when the user signs out", signsOut),
		like("ends every session of a user when the action asks for it", changesAPassword),
		like("ends no session when the action refuses after it asked for it", keepsSessionsWhenTheChangeIsRefused),
		like("ends the oldest session after SESSIONS_PER_USER", endsTheOldestSession(maximumOfRedisSessions)),
		like("ends a session that opens while the password changes", endsSessionsOpenedMeanwhile),
		{Says: "asks everybody to sign in again when SESSION_STORE changes",
			Rules: []string{"J12"}, Step: 7, Run: redisStore().behindAProxy(forgetsTheSessionsOfTheDatabase)},
		{Says: "ends a session when Redis loses it, or the list of its user, and opens none again",
			Rules: []string{"J13"}, Step: 7, Run: onRedisSessions(endsWhatRedisLoses)},
		{Says: "keeps no token in Redis, and ends each session after one day",
			Rules: []string{"J2", "J3"}, Step: 7, Run: onRedisSessions(keepsNoTokenInRedis)},
		{Says: "answers 503 to a token while its Redis is cut, and signs nobody out",
			Rules: []string{"J14", "R5"}, Step: 7, Run: onRedisSessions(waitsForItsSessions((*databases.TCPProxy).Cut))},
		{Says: "answers 503 to a token while its Redis is frozen, and signs nobody out",
			Rules: []string{"J14", "R5"}, Step: 7, Run: onRedisSessions(waitsForItsSessions((*databases.TCPProxy).Freeze))},
		{Says: "keeps the users signed in when its Redis is full, and answers 503 to a new sign in",
			Rules: []string{"R5"}, Step: 7, Run: onRedisSessions(goesOnWithAFullRedis)},
	}
}

const maximumOfRedisSessions = 12

func onRedisSessions(
	run func(context.Context, accountServer, proxiedStore) error,
) func(context.Context, Witness) error {
	return redisStore().behindAProxy(func(ctx context.Context, witness Witness, redis proxiedStore) error {
		settings := redis.chosenBy("SESSION_STORE")
		settings["TRUSTED_PROXIES"] = "127.0.0.1"
		settings["SESSIONS_PER_USER"] = fmt.Sprint(maximumOfRedisSessions)

		return onAccountServer(settings, func(ctx context.Context, server accountServer) error {
			return run(ctx, server, redis)
		})(ctx, witness)
	})
}

func forgetsTheSessionsOfTheDatabase(ctx context.Context, witness Witness, redis proxiedStore) error {
	return onAccountServer(nil, withMember(func(ctx context.Context, server accountServer, member user) error {
		inRedis := func(ctx context.Context, moved accountServer) error {
			member.client = moved.client
			again, err := member.openSession(ctx)

			return errors.Join(member.isSignedOut(ctx), err, again.isSignedIn(ctx))
		}

		return withAccountServer(redis.chosenBy("SESSION_STORE"), inRedis)(ctx, server.project)
	}))(ctx, witness)
}

// endsWhatRedisLoses loses another key each time, with new sessions: a core can clean what a lost key leaves alone. The
// rule asks for two keys: the session, and the list of its user.
func endsWhatRedisLoses(ctx context.Context, server accountServer, redis proxiedStore) error {
	member, err := server.createSignedInUser(ctx, memberEmail, program.CreateMember)
	if err != nil {
		return err
	}

	needed := 0

	for place, keys := 1, 1; place <= keys; place++ {
		var hasEnded bool

		hasEnded, keys, err = member.losesAKey(ctx, redis, place)
		if err != nil {
			return fmt.Errorf("without the key %d of Redis: %w", place, err)
		}

		if hasEnded {
			needed++
		}
	}

	if needed < 2 {
		return fmt.Errorf("the session needs %d of its keys, expected 2 at least", needed)
	}

	return nil
}

// losesAKey says whether the session of this computer ended, and how many keys there were. The phone signed out before.
func (u user) losesAKey(ctx context.Context, redis proxiedStore, place int) (hasEnded bool, keys int, err error) {
	if err = redis.loseEverything(ctx); err != nil {
		return false, 0, err
	}

	address := fmt.Sprintf("203.0.113.%d", place)
	computer, computerErr := u.withTokenOf(u.signInFrom(ctx, address))
	phone, phoneErr := u.withTokenOf(u.signInFrom(ctx, address))
	signedOut := phone.send(ctx, http.MethodDelete, currentSession, "").Is(http.StatusNoContent)

	if err = errors.Join(computerErr, phoneErr, signedOut, computer.isSignedIn(ctx)); err != nil {
		return false, 0, err
	}

	keys, err = redis.askNumber(ctx, fmt.Sprintf(loseKey, place))
	if err != nil {
		return false, 0, err
	}

	hasEnded = computer.isSignedIn(ctx) != nil
	if hasEnded {
		err = computer.isSignedOut(ctx)
	}

	return hasEnded, keys, errors.Join(err, phone.isSignedOut(ctx))
}

func keepsNoTokenInRedis(ctx context.Context, server accountServer, redis proxiedStore) error {
	member, err := server.createSignedInUser(ctx, memberEmail, program.CreateMember)
	if err != nil {
		return err
	}

	return errors.Join(
		redis.holdsNone(ctx, readableForms(member.token)...),
		redis.endsEachKeyWithin(ctx, 24*time.Hour),
	)
}

func waitsForItsSessions(
	silence func(*databases.TCPProxy),
) func(context.Context, accountServer, proxiedStore) error {
	return func(ctx context.Context, server accountServer, redis proxiedStore) error {
		member, err := server.createSignedInUser(ctx, memberEmail, program.CreateMember)
		if err != nil {
			return err
		}

		silence(redis.proxy)

		refused := finishesWithin(silentStoreTimeout, func() error {
			return isUnavailable(member.send(ctx, http.MethodGet, sessions, ""))
		})
		answered := finishesWithin(silentStoreTimeout, func() error {
			return errors.Join(
				server.client.Post(ctx, "/v1/greetings", "").Is(http.StatusNoContent),
				member.signIn(ctx).Is(http.StatusServiceUnavailable),
			)
		})
		warning := logsAWarning(ctx, server.process, redis.failureEvent)

		redis.proxy.Restore()

		return errors.Join(
			refused, answered, warning, eventually(ctx, "Redis", func() error { return member.isSignedIn(ctx) }),
		)
	}
}

func isUnavailable(answer api.Answer) error {
	if err := answer.RefusesWith(http.StatusServiceUnavailable, "service_unavailable"); err != nil {
		return err
	}

	return answer.CheckHeader("Retry-After", "5")
}

func goesOnWithAFullRedis(ctx context.Context, server accountServer, redis proxiedStore) error {
	member, err := server.createSignedInUser(ctx, memberEmail, program.CreateMember)
	if err != nil {
		return err
	}

	if err := redis.limitMemory(ctx, 1); err != nil {
		return err
	}

	full := errors.Join(
		member.isSignedIn(ctx),
		member.signIn(ctx).Is(http.StatusServiceUnavailable),
		member.isSignedIn(ctx),
		logsAWarning(ctx, server.process, "redis.refused"),
	)

	return errors.Join(full, redis.limitMemory(ctx, 0), eventually(ctx, "the memory of Redis", func() error {
		_, err := member.openSession(ctx)

		return err
	}))
}
