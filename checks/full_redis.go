package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"
)

// fullRedis answers what it holds, and refuses to write.
func fullRedis() []Check {
	return []Check{
		{Says: "gives what its cache holds when Redis is full, keeps no new answer and goes on",
			Rules: []string{"R5"}, Step: 7, Run: throughAProxy(redisStore(), "CACHE_STORE", readsWithAFullCache)},
		{Says: "refuses each lock while Redis is full",
			Rules: []string{"R5", "R3"}, Step: 7,
			Run: throughAProxy(redisStore(), "LOCK_STORE", refusesLocksWhenRedisIsFull)},
	}
}

func readsWithAFullCache(ctx context.Context, server priceServer, redis proxiedStore) error {
	known, knownErr := server.createPrice(ctx)
	unknown, unknownErr := server.createPrice(ctx)

	before, beforeErr := server.read(ctx, known)
	if err := errors.Join(knownErr, unknownErr, beforeErr, redis.limitMemory(ctx, 1)); err != nil {
		return err
	}

	started := time.Now()
	during, duringErr := server.read(ctx, known)
	if duringErr == nil && during.Reading != before.Reading {
		duringErr = errors.New("a full Redis still holds this answer, and the core asked the database")
	}

	isKept, newErr := server.readTwice(ctx, unknown)
	if newErr == nil && isKept {
		newErr = errors.New("the core kept a new answer somewhere else than in Redis")
	}

	if waited := time.Since(started); waited > silentStoreTimeout {
		newErr = errors.Join(newErr, fmt.Errorf("three answers took %s with a full Redis", waited))
	}

	return errors.Join(
		duringErr, newErr,
		server.changePrice(ctx, known),
		server.hasAmount(ctx, known, 6),
		logsAWarning(ctx, server.process, fullRedisEvent),
		redis.limitMemory(ctx, 0),
		eventually(ctx, "the memory of Redis", func() error { return server.keeps(ctx, unknown) }),
		server.hasAmount(ctx, known, 6),
	)
}

// changePrice makes the amount 6, and asks the cache to forget the price.
func (s priceServer) changePrice(ctx context.Context, address string) error {
	return s.client.Post(ctx, address+"/changes", `{"amount":6}`).Is(http.StatusNoContent)
}

func (s priceServer) hasAmount(ctx context.Context, address string, amount int) error {
	price, err := s.read(ctx, address)
	if err == nil && price.Amount != amount {
		err = fmt.Errorf("GET %s gives the amount %d, expected %d", address, price.Amount, amount)
	}

	return err
}

func refusesLocksWhenRedisIsFull(ctx context.Context, server priceServer, redis proxiedStore) error {
	err := errors.Join(server.importPrices(ctx, 0).Is(http.StatusNoContent), redis.limitMemory(ctx, 1))
	if err != nil {
		return err
	}

	return errors.Join(
		finishesWithin(silentStoreTimeout, func() error {
			return errors.Join(isBusy(server.importPrices(ctx, 0)), isBusy(server.importPrices(ctx, 0)))
		}),
		logsAWarning(ctx, server.process, fullRedisEvent),
		redis.limitMemory(ctx, 0),
		eventually(ctx, "the memory of Redis", func() error {
			return server.importPrices(ctx, 0).Is(http.StatusNoContent)
		}),
	)
}
