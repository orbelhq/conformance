package checks

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/program"
)

const (
	// silentStoreTimeout is for requests at once: each one waits a second, and the rest is for its own work.
	silentStoreTimeout = 3 * time.Second
	// restTimeout is for five requests in a row, while the core leaves the silent store alone. Five waits last longer.
	restTimeout = 2 * time.Second
)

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

// proxiedStore is a store that runs behind a proxy, which can cut it or freeze it.
type proxiedStore struct {
	remoteStore

	database *databases.Database
	proxy    *databases.TCPProxy
}

func (s remoteStore) behindAProxy(
	run func(context.Context, Witness, proxiedStore) error,
) func(context.Context, Witness) error {
	return onDatabase(
		s.configuration,
		func(ctx context.Context, witness Witness, database *databases.Database) error {
			proxy, err := databases.NewTCPProxy(ctx, database.HostAndPort("127.0.0.1"))
			if err != nil {
				return err
			}

			return errors.Join(run(ctx, witness, proxiedStore{s, database, proxy}), proxy.Close())
		},
	)
}

// chosenBy gives the address of the proxy, and each of these settings asks for this store.
func (s proxiedStore) chosenBy(names ...string) program.Settings {
	chosen := program.Settings{s.addressName: s.settingValue + "://" + s.proxy.HostAndPort()}
	for _, name := range names {
		chosen[name] = s.settingValue
	}

	return chosen
}

// logsAWarning expects a line at the level warn with this event.
func logsAWarning(ctx context.Context, server *program.Server, event string) error {
	last := api.Client{Address: server.Address}.Get(ctx, unknownPlace)
	if _, err := server.Output.WaitForRequestLines(ctx, last.RequestID); err != nil {
		return err
	}

	lines, err := server.Output.Lines()
	if err != nil {
		return err
	}

	isThere := func(line program.Line) bool { return line["event.name"] == event && line["level"] == "warn" }
	if !slices.ContainsFunc(lines, isThere) {
		return fmt.Errorf("no line of the logs says %s at the level warn", event)
	}

	return nil
}
