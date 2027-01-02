package checks

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"

	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/program"
)

func storeSettings() []Check {
	return []Check{
		{Says: "refuses to start with a store that a setting does not accept, and names those that it accepts",
			Rules: []string{"K19", "L9", "R7"}, Step: 7, Run: refusesUnknownStores},
		{Says: "refuses to start with sessions in Memcached, or in Redis without its address",
			Rules: []string{"J12", "K19", "R1", "R7"}, Step: 7, Run: onAccountWitness(refusesWrongSessionStores)},
		{Says: "refuses to start with a store whose address is missing or wrong",
			Rules: []string{"P2", "R1", "R7", "T2"}, Step: 7, Run: refusesStoresWithoutAddress},
		{Says: "sends its sessions, limits and idempotency keys to no store that the project only gives the address of",
			Rules: []string{"K19", "R1", "R7"}, Step: 7, Run: leavesUnusedStoresAlone},
		{Says: "starts before its Redis and its Memcached",
			Rules: []string{"Y2"}, Step: 7, Run: startsBeforeItsStores},
	}
}

func refusesUnknownStores(ctx context.Context, witness Witness) error {
	unknown := func(setting, word string, says ...string) startRefusal {
		addresses := program.Settings{"REDIS_URL": "redis://127.0.0.1:6379", "MEMCACHED_URL": "memcached://127.0.0.1:11211"}
		addresses[setting] = word

		return startRefusal{addresses, append(says, setting, "database", "redis")}
	}

	return checkEach(map[string]startRefusal{
		"the cache in an unknown store":     unknown("CACHE_STORE", misplacedValue, "memcached"),
		"the limits in an unknown store":    unknown("RATE_LIMIT_STORE", misplacedValue),
		"the limits in Memcached":           unknown("RATE_LIMIT_STORE", "memcached"),
		"the locks in an unknown store":     unknown("LOCK_STORE", misplacedValue),
		"the locks in Memcached":            unknown("LOCK_STORE", "memcached"),
		"the idempotency keys in Memcached": unknown("IDEMPOTENCY_STORE", "memcached"),
	}, func(wrong startRefusal) error { return wrong.check(ctx, witness) })
}

func refusesStoresWithoutAddress(ctx context.Context, witness Witness) error {
	return checkEach(map[string]startRefusal{
		"the cache in Redis":     {program.Settings{"CACHE_STORE": "redis"}, []string{"CACHE_STORE", "REDIS_URL"}},
		"the cache in Memcached": {program.Settings{"CACHE_STORE": "memcached"}, []string{"CACHE_STORE", "MEMCACHED_URL"}},
		"the limits in Redis":    {program.Settings{"RATE_LIMIT_STORE": "redis"}, []string{"RATE_LIMIT_STORE", "REDIS_URL"}},
		"the idempotency keys in Redis": {
			program.Settings{"IDEMPOTENCY_STORE": "redis"}, []string{"IDEMPOTENCY_STORE", "REDIS_URL"},
		},
		"the cache in a Redis whose address is wrong": {
			program.Settings{"CACHE_STORE": "redis", "REDIS_URL": misplacedValue}, []string{"REDIS_URL"},
		},
		"the cache in a Memcached whose address is wrong": {
			program.Settings{"CACHE_STORE": "memcached", "MEMCACHED_URL": misplacedValue}, []string{"MEMCACHED_URL"},
		},
		"the locks in Redis": {program.Settings{"LOCK_STORE": "redis"}, []string{"LOCK_STORE", "REDIS_URL"}},
	}, func(wrong startRefusal) error { return wrong.check(ctx, witness) })
}

func refusesWrongSessionStores(ctx context.Context, witness Witness) error {
	key := encryptionKey("a")
	inMemcached := program.Settings{
		"ENCRYPTION_KEY": key, "MEMCACHED_URL": "memcached://127.0.0.1:11211", "SESSION_STORE": "memcached",
	}
	withoutAddress := program.Settings{"ENCRYPTION_KEY": key, "SESSION_STORE": "redis"}

	return errors.Join(
		startRefusal{inMemcached, []string{"SESSION_STORE", "database", "redis"}}.check(ctx, witness),
		startRefusal{withoutAddress, []string{"SESSION_STORE", "REDIS_URL"}}.check(ctx, witness),
	)
}

// startsBeforeItsStores gives an address that closes every connection.
func startsBeforeItsStores(ctx context.Context, witness Witness) error {
	silent, err := databases.NewConnectionCounter(ctx)
	if err != nil {
		return err
	}

	addresses := program.Settings{
		"REDIS_URL":        "redis://" + silent.HostAndPort(),
		"MEMCACHED_URL":    "memcached://" + silent.HostAndPort(),
		"RATE_LIMIT_STORE": "redis",
		"LOCK_STORE":       "redis",
	}

	err = checkEach(map[string]string{"Redis": "redis", "Memcached": "memcached"}, func(cache string) error {
		settings := maps.Clone(addresses)
		settings["CACHE_STORE"] = cache

		return onServer(settings, storesAParcel)(ctx, witness)
	})

	return errors.Join(err, silent.Close())
}

// leavesUnusedStoresAlone gives addresses that count who comes. The requests use sessions, limits and idempotency keys.
func leavesUnusedStoresAlone(ctx context.Context, witness Witness) error {
	redis, err := databases.NewConnectionCounter(ctx)
	if err != nil {
		return err
	}

	memcached, err := databases.NewConnectionCounter(ctx)
	if err != nil {
		return errors.Join(err, redis.Close())
	}

	settings := program.Settings{
		"REDIS_URL":         "redis://" + redis.HostAndPort(),
		"MEMCACHED_URL":     "memcached://" + memcached.HostAndPort(),
		"IDEMPOTENCY_STORE": "database",
	}
	err = onAccountServer(settings, writesANoteOnce)(ctx, witness)

	return errors.Join(err, hasNoConnection("Redis", redis), hasNoConnection("Memcached", memcached))
}

func writesANoteOnce(ctx context.Context, server accountServer) error {
	member, err := server.createSignedInUser(ctx, memberEmail, program.CreateMember)
	if err != nil {
		return err
	}

	request := withKey(newIdempotencyKey(), notes, "{"+field("text", "hello")+"}")
	request.Headers["Authorization"] = "Bearer " + member.token

	return server.client.Send(ctx, request).Is(http.StatusCreated)
}

func hasNoConnection(store string, counter *databases.ConnectionCounter) error {
	err := counter.Close()
	if connections := counter.Connections(); connections > 0 {
		err = errors.Join(err, fmt.Errorf("%s received %d connections, and no setting asks to use it", store, connections))
	}

	return err
}
