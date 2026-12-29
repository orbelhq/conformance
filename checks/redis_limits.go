package checks

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/program"
)

func redisLimits() []Check {
	cut, freeze := (*databases.TCPProxy).Cut, (*databases.TCPProxy).Freeze

	return []Check{
		{Says: "counts REQUESTS_PER_MINUTE for all the servers together, in Redis",
			Rules: []string{"H18"}, Step: 7,
			Run: onTwoServersWithRedisLimits(sharesRequestsPerMinuteInRedis)},
		{Says: "holds the limit of a route for all the servers together, in Redis",
			Rules: []string{"H19"}, Step: 7,
			Run: onTwoServersWithRedisLimits(func(ctx context.Context, one, other api.Client, redis proxiedStore) error {
				return errors.Join(
					exportTogether(ctx, one, other),
					redis.endsEachKeyWithin(ctx, time.Hour),
					redis.countsAgain(ctx, func() error { return exportTogether(ctx, one, other) }),
				)
			})},
		{Says: "holds the limit of a route in the database when Redis is cut",
			Rules: []string{"H23", "R5"}, Step: 7, Run: onTwoServersWithRedisLimits(exportsWithoutRedis(cut))},
		{Says: "holds the limit of a route in the database when Redis is frozen",
			Rules: []string{"H23", "R5"}, Step: 7, Run: onTwoServersWithRedisLimits(exportsWithoutRedis(freeze))},
		{Says: "holds REQUESTS_PER_MINUTE in memory when Redis is cut",
			Rules: []string{"H23", "R5"}, Step: 7, Run: redisStore().behindAProxy(countsWithoutRedis(cut))},
		{Says: "holds REQUESTS_PER_MINUTE in memory when Redis is frozen",
			Rules: []string{"H23", "R5"}, Step: 7, Run: redisStore().behindAProxy(countsWithoutRedis(freeze))},
	}
}

type redisLimitsCheck func(ctx context.Context, one, other api.Client, redis proxiedStore) error

func onTwoServersWithRedisLimits(run redisLimitsCheck) func(context.Context, Witness) error {
	return redisStore().behindAProxy(func(ctx context.Context, witness Witness, redis proxiedStore) error {
		return onTwoServersWith(redisLimitSettings(redis), func(ctx context.Context, one, other api.Client) error {
			return run(ctx, one, other, redis)
		})(ctx, witness)
	})
}

func sharesRequestsPerMinuteInRedis(ctx context.Context, one, other api.Client, redis proxiedStore) error {
	count := func() error { return acceptsFromOneCaller(ctx, perMinute, one, other) }

	return errors.Join(letServersMeet(ctx, one, other), count(), redis.countsAgain(ctx, count))
}

// exportsWithoutRedis spends the limit of the route on both servers: a count in memory would accept more.
func exportsWithoutRedis(silence func(*databases.TCPProxy)) redisLimitsCheck {
	return func(ctx context.Context, one, other api.Client, redis proxiedStore) error {
		silence(redis.proxy)

		return finishesWithin(2*silentStoreTimeout, func() error { return exportTogether(ctx, one, other) })
	}
}

func countsWithoutRedis(
	silence func(*databases.TCPProxy),
) func(context.Context, Witness, proxiedStore) error {
	return func(ctx context.Context, witness Witness, redis proxiedStore) error {
		return onNewSQLiteServer(
			redisLimitSettings(redis),
			func(ctx context.Context, server *program.Server) error {
				silence(redis.proxy)

				client := api.Client{Address: server.Address}
				limited := finishesWithin(2*silentStoreTimeout, func() error {
					return acceptsRequestsPerMinute(ctx, client)
				})
				warning := logsAWarning(ctx, server, redis.failureEvent)

				redis.proxy.Restore()

				return errors.Join(limited, warning, eventually(ctx, "Redis", func() error {
					client.Get(ctx, countries+"FR")

					return redis.holdsSomething(ctx)
				}))
			},
		)(ctx, witness)
	}
}

func redisLimitSettings(redis proxiedStore) program.Settings {
	settings := redis.chosenBy("RATE_LIMIT_STORE")
	settings["REQUESTS_PER_MINUTE"] = strconv.Itoa(perMinute)

	return settings
}

// letServersMeet waits until each server knows the other one, which takes 10 seconds without Redis. A server that then
// takes only its part of the limit is wrong with Redis.
func letServersMeet(ctx context.Context, servers ...api.Client) error {
	time.Sleep(12 * time.Second)

	var failures []error
	for _, server := range servers {
		failures = append(failures, server.Get(ctx, "/health/live").Is(http.StatusNoContent))
	}

	return errors.Join(failures...)
}

// countsAgain empties Redis: a limit that was reached starts again only when it was counted there.
func (s proxiedStore) countsAgain(ctx context.Context, count func() error) error {
	return errors.Join(s.loseEverything(ctx), count())
}
