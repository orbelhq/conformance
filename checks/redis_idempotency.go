package checks

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/program"
)

func redisIdempotency() []Check {
	like := func(says string, run func(context.Context, api.Client) error) Check {
		return Check{
			Says: says + ", with the keys in Redis", Rules: []string{"T2", "H10"}, Step: 7,
			Run: onRedisIdempotency(func(ctx context.Context, client api.Client, _ proxiedStore) error {
				return run(ctx, client)
			}),
		}
	}

	return []Check{
		like("does once a request that comes twice with the same key", weighsOnce),
		like("makes the second request wait for the answer of the first", waitsForTheFirst),
		like("refuses a key that was used for another request", refusesAUsedKey),
		like("does not keep the key of a request that was refused, or that failed", forgetsARefusal),
		{Says: "keeps apart the same key of two users, with the keys in Redis",
			Rules: []string{"T2", "H10"}, Step: 7,
			Run: redisStore().behindAProxy(func(ctx context.Context, witness Witness, redis proxiedStore) error {
				return onAccountServer(redis.chosenBy("IDEMPOTENCY_STORE"), separatesTheKeysOfUsers)(ctx, witness)
			})},
		{Says: "keeps neither the key nor the answer in a form that Redis can show, for 24 hours",
			Rules: []string{"T2", "H10"}, Step: 7, Run: onRedisIdempotency(hidesTheKeyAndTheAnswerInRedis)},
		{Says: "answers 503 to a request with a key while its Redis is cut, and goes on without a key",
			Rules: []string{"R5", "T2"}, Step: 7,
			Run: onRedisIdempotency(refusesKeysWithoutRedis((*databases.TCPProxy).Cut))},
		{Says: "answers 503 to a request with a key while its Redis is frozen, and goes on without a key",
			Rules: []string{"R5", "T2"}, Step: 7,
			Run: onRedisIdempotency(refusesKeysWithoutRedis((*databases.TCPProxy).Freeze))},
		{Says: "answers 503 to a new key when its Redis is full, and gives back an answer that it kept",
			Rules: []string{"R5", "T2"}, Step: 7, Run: onRedisIdempotency(refusesOnlyNewKeysWhenRedisIsFull)},
	}
}

func onRedisIdempotency(
	run func(context.Context, api.Client, proxiedStore) error,
) func(context.Context, Witness) error {
	return redisStore().behindAProxy(func(ctx context.Context, witness Witness, redis proxiedStore) error {
		return onServer(
			redis.chosenBy("IDEMPOTENCY_STORE"),
			func(ctx context.Context, server *program.Server) error {
				return run(ctx, api.Client{Address: server.Address}, redis)
			},
		)(ctx, witness)
	})
}

func hidesTheKeyAndTheAnswerInRedis(ctx context.Context, client api.Client, redis proxiedStore) error {
	const label = "A very private label"

	key := newIdempotencyKey()

	answer := client.Send(ctx, withKey(key, parcels, parcelBody(field("label", label))))
	if err := answer.Is(http.StatusCreated); err != nil {
		return err
	}

	return errors.Join(redis.holdsNone(ctx, key, label), redis.endsEachKeyWithin(ctx, 24*time.Hour))
}

func refusesKeysWithoutRedis(
	silence func(*databases.TCPProxy),
) func(context.Context, api.Client, proxiedStore) error {
	return func(ctx context.Context, client api.Client, redis proxiedStore) error {
		address, _, err := register(ctx, client)
		if err != nil {
			return err
		}

		silence(redis.proxy)

		weighing := withKey(newIdempotencyKey(), address+"/weighings", `{"grams":5}`)
		refused := finishesWithin(silentStoreTimeout, func() error {
			return client.Send(ctx, weighing).Is(http.StatusServiceUnavailable)
		})
		withoutKey := errors.Join(
			hasGrams(ctx, client, address, 0),
			client.Post(ctx, address+"/weighings", `{"grams":3}`).Is(http.StatusOK),
		)

		// What the core had sent to a frozen Redis is lost: it must not reach it late.
		redis.proxy.Cut()
		redis.proxy.Restore()

		return errors.Join(
			refused,
			withoutKey,
			eventually(ctx, "Redis", func() error { return client.Send(ctx, weighing).Is(http.StatusOK) }),
			hasGrams(ctx, client, address, 8),
		)
	}
}

func refusesOnlyNewKeysWhenRedisIsFull(ctx context.Context, client api.Client, redis proxiedStore) error {
	address, _, err := register(ctx, client)
	if err != nil {
		return err
	}

	kept := withKey(newIdempotencyKey(), address+"/weighings", `{"grams":5}`)
	first := client.Send(ctx, kept)

	if err := errors.Join(first.Is(http.StatusOK), redis.limitMemory(ctx, 1)); err != nil {
		return err
	}

	weighing := withKey(newIdempotencyKey(), address+"/weighings", `{"grams":7}`)
	again := client.Send(ctx, kept)
	full := errors.Join(
		again.Is(http.StatusOK),
		repeats(again, first),
		finishesWithin(silentStoreTimeout, func() error {
			return client.Send(ctx, weighing).Is(http.StatusServiceUnavailable)
		}),
		client.Post(ctx, address+"/weighings", `{"grams":3}`).Is(http.StatusOK),
		hasGrams(ctx, client, address, 8),
	)

	return errors.Join(
		full,
		redis.limitMemory(ctx, 0),
		eventually(ctx, "the memory of Redis", func() error { return client.Send(ctx, weighing).Is(http.StatusOK) }),
		hasGrams(ctx, client, address, 15),
	)
}
