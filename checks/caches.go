package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/program"
)

// keysWithoutEnd names the keys of Redis that never end, for which PTTL answers -1. It says it when there is no key.
const keysWithoutEnd = `EVAL "local keys, wrong = redis.call('KEYS', '*'), {} ` +
	`if #keys == 0 then return 'none is kept' end ` +
	`for _, key in ipairs(keys) do if redis.call('PTTL', key) == -1 then table.insert(wrong, key) end end ` +
	`return table.concat(wrong, ' ')" 0`

func caches() []Check {
	rules := []string{"R4"}

	return slices.Concat(
		onEachCacheStore(Check{Says: "keeps an answer until it ends", Rules: rules, Step: 7}, keepsUntilTheEnd),
		onEachCacheStore(Check{Says: "keeps an answer for more than 30 days", Rules: rules, Step: 7},
			func(ctx context.Context, server priceServer) error {
				address, err := server.createPrice(ctx)

				if err != nil {
					return err
				}

				return server.keeps(ctx, address+"/long-readings")
			}),
		onEachCacheStore(Check{Says: "forgets what changed, once the change is stored", Rules: rules, Step: 7},
			forgetsAfterTheTransaction),
		onEachCacheStore(Check{Says: "forgets nothing when the change is refused", Rules: rules, Step: 7},
			keepsAfterARefusal),
		onEachCacheStore(Check{Says: "asks the database once when ten callers miss the same answer", Rules: rules, Step: 7},
			readsOnceForTenCallers),
		[]Check{
			{Says: "keeps a long answer whole, in MySQL", Rules: []string{"R4"}, Step: 7,
				Run: onDatabase(databases.MySQL(mySQL), keepsALongAnswer)},
			{Says: "gives an end to each thing that it keeps in Redis",
				Rules: []string{"R4"}, Step: 7, Run: onDatabase(redisStore().configuration, leavesNothingWithoutEnd)},
		},
	)
}

func keepsUntilTheEnd(ctx context.Context, server priceServer) error {
	address, err := server.createPrice(ctx)
	if err != nil {
		return err
	}

	hourly, hourlyErr := server.read(ctx, address)
	first, firstErr := server.read(ctx, address+"/brief-readings")

	// One second, and what a cache that counts in whole seconds can add.
	time.Sleep(2100 * time.Millisecond)

	later, laterErr := server.read(ctx, address)
	if hourly.Reading != later.Reading {
		laterErr = errors.Join(laterErr, errors.New("an answer kept for one hour is gone after two seconds"))
	}

	second, secondErr := server.read(ctx, address+"/brief-readings")
	if first.Reading == second.Reading {
		secondErr = errors.Join(secondErr, errors.New("an answer kept for one second is still there after two"))
	}

	return errors.Join(hourlyErr, firstErr, laterErr, secondErr)
}

// forgetsAfterTheTransaction reads while the change waits: a cache that forgot too early keeps the old price again.
func forgetsAfterTheTransaction(ctx context.Context, server priceServer) error {
	address, err := server.createPrice(ctx)
	if err != nil {
		return err
	}

	if err := server.keeps(ctx, address); err != nil {
		return err
	}

	changed := make(chan api.Answer, 1)
	go func() {
		changed <- server.client.Post(ctx, address+"/changes", `{"amount":6,"seconds":2}`)
	}()

	time.Sleep(time.Second)

	during, duringErr := server.read(ctx, address)
	answer := <-changed
	after, afterErr := server.read(ctx, address)

	if err := errors.Join(duringErr, answer.Is(http.StatusNoContent), afterErr); err != nil {
		return err
	}

	if during.Amount != 5 || after.Amount != 6 {
		return fmt.Errorf("the price is %d during its change and %d after, expected 5 then 6", during.Amount, after.Amount)
	}

	return nil
}

func keepsAfterARefusal(ctx context.Context, server priceServer) error {
	address, err := server.createPrice(ctx)
	if err != nil {
		return err
	}

	before, beforeErr := server.read(ctx, address)
	refused := server.client.Post(ctx, address+"/refused-changes", `{"amount":6}`)
	after, afterErr := server.read(ctx, address)

	if before.Reading != after.Reading {
		afterErr = errors.Join(afterErr, errors.New("the cache forgot a price that did not change"))
	}

	return errors.Join(beforeErr, refused.RefusesWith(http.StatusConflict, "price_refused"), afterErr)
}

func readsOnceForTenCallers(ctx context.Context, server priceServer) error {
	address, err := server.createPrice(ctx)
	if err != nil {
		return err
	}

	readings := map[string]bool{}

	for _, answer := range atOnce(10, func() api.Answer { return server.client.Get(ctx, address+"/slow-readings") }) {
		var price priceView
		if err := answer.Read(http.StatusOK, &price); err != nil {
			return err
		}

		readings[price.Reading] = true
	}

	if len(readings) != 1 {
		return fmt.Errorf("ten callers at once received %d different readings, expected the same one", len(readings))
	}

	return nil
}

func leavesNothingWithoutEnd(ctx context.Context, witness Witness, redis *databases.Database) error {
	return onPriceServer(
		redisStore().settings("CACHE_STORE", redis.Address()),
		func(ctx context.Context, server priceServer) error {
			address, err := server.createPrice(ctx)
			if err != nil {
				return err
			}

			if _, err = server.read(ctx, address); err != nil {
				return err
			}

			wrong, err := redis.Run(ctx, keysWithoutEnd)
			if err == nil && wrong != "" {
				err = fmt.Errorf("the keys of Redis: %s", wrong)
			}

			return err
		},
	)(ctx, witness)
}

// keepsALongAnswer reads 200000 bytes: a TEXT of MySQL holds 65535.
func keepsALongAnswer(ctx context.Context, witness Witness, database *databases.Database) error {
	settings := program.Settings{"DATABASE_URL": database.Address()}

	return onPriceServer(settings, func(ctx context.Context, server priceServer) error {
		address, err := server.createPrice(ctx)
		if err != nil {
			return err
		}

		var first, second struct {
			Reading     string `json:"reading"`
			Description string `json:"description"`
		}

		err = errors.Join(
			server.client.Get(ctx, address+"/large-readings").Read(http.StatusOK, &first),
			server.client.Get(ctx, address+"/large-readings").Read(http.StatusOK, &second),
		)
		if err == nil && first != second {
			err = errors.New("the cache did not give the long answer that it had to keep")
		}

		if letters := strings.Count(second.Description, "é"); err == nil && letters != 100_000 {
			err = fmt.Errorf("the answer has %d letters é, expected 100000", letters)
		}

		return err
	})(ctx, witness)
}
