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

// comfortLocks are those that avoid a work done twice. They protect no data.
func comfortLocks() []Check {
	inRedis := func(run func(context.Context, priceServer) error) func(context.Context, Witness) error {
		return onDatabase(redisStore().configuration,
			func(ctx context.Context, witness Witness, redis *databases.Database) error {
				return onPriceServer(redisStore().settings("LOCK_STORE", redis.Address()), run)(ctx, witness)
			})
	}

	return []Check{
		{Says: "refuses a lock that is taken at once, and gives it once it is free, in the database",
			Rules: []string{"R3"}, Step: 7, Run: onPriceServer(nil, refusesATakenLock)},
		{Says: "refuses a lock that is taken at once, and gives it once it is free, in Redis",
			Rules: []string{"R3"}, Step: 7, Run: inRedis(refusesATakenLock)},
		{Says: "frees a lock after its time, and lets only its owner release it, in the database",
			Rules: []string{"R3"}, Step: 7, Run: onPriceServer(nil, keepsTheLockOfTheNextOwner)},
		{Says: "frees a lock after its time, and lets only its owner release it, in Redis",
			Rules: []string{"R3"}, Step: 7, Run: inRedis(keepsTheLockOfTheNextOwner)},
		{Says: "refuses each lock while Redis is cut",
			Rules: []string{"R5", "R3"}, Step: 7,
			Run: throughAProxy(redisStore(), "LOCK_STORE", refusesLocksWithout((*databases.TCPProxy).Cut))},
		{Says: "refuses each lock while Redis is frozen",
			Rules: []string{"R5", "R3"}, Step: 7,
			Run: throughAProxy(redisStore(), "LOCK_STORE", refusesLocksWithout((*databases.TCPProxy).Freeze))},
		{Says: "leaves no refused lock in a Redis that wakes up, one second later",
			Rules: []string{"R5", "R3"}, Step: 7,
			Run: throughAProxy(redisStore(), "LOCK_STORE", leavesNoRefusedLock)},
		{Says: "takes its locks in the database when only the address of Redis is given",
			Rules: []string{"R1", "R3"}, Step: 7, Run: takesNoLockInRedis},
	}
}

func (s priceServer) importPrices(ctx context.Context, seconds int) api.Answer {
	return s.client.Post(ctx, priceImports, fmt.Sprintf(`{"seconds":%d}`, seconds))
}

// startImport gives the answer later, and lets the import take its lock.
func (s priceServer) startImport(ctx context.Context, seconds int) <-chan api.Answer {
	answer := make(chan api.Answer, 1)
	go func() { answer <- s.importPrices(ctx, seconds) }()

	time.Sleep(time.Second)

	return answer
}

// importSeveralAtOnce makes the core open its connections to Redis: on a new one, a core may send nothing of its lock.
func (s priceServer) importSeveralAtOnce(ctx context.Context) []api.Answer {
	return atOnce(16, func() api.Answer { return s.importPrices(ctx, 0) })
}

func refusesATakenLock(ctx context.Context, server priceServer) error {
	first := server.startImport(ctx, 3)
	started := time.Now()
	refused := isBusy(server.importPrices(ctx, 0))

	if waited := time.Since(started); waited > time.Second {
		refused = errors.Join(refused, fmt.Errorf("the refusal took %s, and nobody waits for a lock", waited))
	}

	return errors.Join(
		refused,
		(<-first).Is(http.StatusNoContent),
		server.importPrices(ctx, 0).Is(http.StatusNoContent),
	)
}

// keepsTheLockOfTheNextOwner starts an import that lasts longer than its lock, which is for 4 seconds. The second one
// takes the lock, and still has it when the first one ends. No rule says what the first one answers.
func keepsTheLockOfTheNextOwner(ctx context.Context, server priceServer) error {
	first := server.startImport(ctx, 8)

	time.Sleep(5 * time.Second)

	second := server.startImport(ctx, 3)
	if len(first) > 0 {
		return errors.New("the first import ended before its time: it had to wait 8 seconds")
	}

	<-first

	refused := isBusy(server.importPrices(ctx, 0))

	return errors.Join(refused, (<-second).Is(http.StatusNoContent))
}

func refusesLocksWithout(
	silence func(*databases.TCPProxy),
) func(context.Context, priceServer, proxiedStore) error {
	return func(ctx context.Context, server priceServer, redis proxiedStore) error {
		if err := server.importPrices(ctx, 0).Is(http.StatusNoContent); err != nil {
			return err
		}

		silence(redis.proxy)

		refused := finishesWithin(silentStoreTimeout, func() error {
			return errors.Join(isBusy(server.importPrices(ctx, 0)), isBusy(server.importPrices(ctx, 0)))
		})

		redis.proxy.Restore()

		return errors.Join(refused, eventually(ctx, "Redis", func() error {
			return server.importPrices(ctx, 0).Is(http.StatusNoContent)
		}))
	}
}

// leavesNoRefusedLock lets Redis read late a request that nobody waits for any more. It counts the keys and asks for no
// other lock, because a core may leave a silent Redis alone for a while.
func leavesNoRefusedLock(ctx context.Context, server priceServer, redis proxiedStore) error {
	taken, err := countOf(server.importSeveralAtOnce(ctx), http.StatusNoContent, http.StatusServiceUnavailable)
	if err != nil || taken == 0 {
		return errors.Join(err, fmt.Errorf("%d imports took the lock, expected one or more", taken))
	}

	before, err := redis.askNumber(ctx, keyCount)
	if err != nil {
		return err
	}

	redis.proxy.Freeze()

	refused := areBusy(server.importSeveralAtOnce(ctx))

	redis.proxy.Restore()

	if err = errors.Join(refused, sleep(ctx, time.Second)); err != nil {
		return err
	}

	after, err := redis.askNumber(ctx, keyCount)
	if err == nil && after > before {
		err = fmt.Errorf("a lock that nobody has stays in Redis: it holds %d keys, expected %d", after, before)
	}

	return err
}

func takesNoLockInRedis(ctx context.Context, witness Witness) error {
	redis, err := databases.NewConnectionCounter(ctx)
	if err != nil {
		return err
	}

	settings := program.Settings{"REDIS_URL": "redis://" + redis.HostAndPort()}
	err = onPriceServer(settings, func(ctx context.Context, server priceServer) error {
		return server.importPrices(ctx, 0).Is(http.StatusNoContent)
	})(ctx, witness)

	return errors.Join(err, hasNoConnection("Redis", redis))
}
