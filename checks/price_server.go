package checks

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/program"
)

const (
	prices       = "/v1/prices"
	priceImports = "/v1/price-imports"
)

// priceServer is a server of the witness that has a cache.
type priceServer struct {
	process *program.Server
	client  api.Client
}

type priceView struct {
	ID      string `json:"id"`
	Amount  int    `json:"amount"`
	Reading string `json:"reading"`
}

// onCacheWitness gives a check the witness that has a cache.
func onCacheWitness(run func(context.Context, Witness) error) func(context.Context, Witness) error {
	return onWitnessIn("cache", run)
}

// onPriceServer gives a check a server that keeps its cache in its database, unless these settings say otherwise.
func onPriceServer(
	settings program.Settings,
	run func(context.Context, priceServer) error,
) func(context.Context, Witness) error {
	all := program.Settings{"CACHE_STORE": "database"}
	maps.Copy(all, settings)

	return onCacheWitness(onServer(all, func(ctx context.Context, process *program.Server) error {
		return run(ctx, priceServer{process, api.Client{Address: process.Address}})
	}))
}

// remoteStore is Redis or Memcached.
type remoteStore struct {
	name string
	// rule is the one of the outages of this store.
	rule          string
	settingValue  string
	addressName   string
	configuration databases.Configuration
	// failureEvent says in the logs that it does not answer.
	failureEvent string
}

func redisStore() remoteStore {
	return remoteStore{"Redis", "R5", "redis", "REDIS_URL", databases.Redis(), "redis.failed"}
}

func memcachedStore() remoteStore {
	return remoteStore{"Memcached", "R7", "memcached", "MEMCACHED_URL", databases.Memcached(), "cache.failed"}
}

func (s remoteStore) settings(setting, address string) program.Settings {
	return program.Settings{setting: s.settingValue, s.addressName: address}
}

// onEachCacheStore makes three checks of one: with the cache in the database, in Redis and in Memcached.
func onEachCacheStore(check Check, run func(context.Context, priceServer) error) []Check {
	inDatabase := check
	inDatabase.Says += ", in the database"
	inDatabase.Run = onPriceServer(nil, run)
	all := []Check{inDatabase}

	for _, store := range []remoteStore{redisStore(), memcachedStore()} {
		remote := check
		remote.Says += ", in " + store.name
		remote.Rules = append(slices.Clone(check.Rules), store.rule)
		remote.Run = onDatabase(
			store.configuration,
			func(ctx context.Context, witness Witness, database *databases.Database) error {
				return onPriceServer(store.settings("CACHE_STORE", database.Address()), run)(ctx, witness)
			},
		)
		all = append(all, remote)
	}

	return all
}

// createPrice gives the address of a new price, whose amount is 5.
func (s priceServer) createPrice(ctx context.Context) (string, error) {
	var created priceView

	if err := s.client.Post(ctx, prices, `{"amount":5}`).Read(http.StatusCreated, &created); err != nil {
		return "", err
	}

	return prices + "/" + created.ID, nil
}

func (s priceServer) read(ctx context.Context, address string) (priceView, error) {
	var price priceView

	answer := s.client.Get(ctx, address)

	err := answer.Read(http.StatusOK, &price)
	if err == nil && price.Reading == "" {
		err = answer.Wrong("the field reading is empty")
	}

	return price, err
}

// readTwice says whether both answers come from one read of the database.
func (s priceServer) readTwice(ctx context.Context, address string) (bool, error) {
	first, firstErr := s.read(ctx, address)
	second, secondErr := s.read(ctx, address)

	return first.Reading == second.Reading, errors.Join(firstErr, secondErr)
}

func (s priceServer) keeps(ctx context.Context, address string) error {
	isKept, err := s.readTwice(ctx, address)
	if err == nil && !isKept {
		err = fmt.Errorf("GET %s asked the database twice, and the cache had to answer the second time", address)
	}

	return err
}
