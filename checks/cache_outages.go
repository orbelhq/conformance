package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/databases"
)

func cacheOutages() []Check {
	survives := func(store remoteStore, how string, silence func(*databases.TCPProxy)) Check {
		run := func(ctx context.Context, server priceServer, proxy *databases.TCPProxy) error {
			return server.survives(ctx, proxy, silence, store.failureEvent)
		}

		return Check{
			Says:  fmt.Sprintf("goes on without its cache when %s is %s, and uses it again once it is back", store.name, how),
			Rules: []string{store.rule}, Step: 7,
			Run: throughAProxy(store, "CACHE_STORE", run),
		}
	}
	cut, freeze := (*databases.TCPProxy).Cut, (*databases.TCPProxy).Freeze

	return []Check{
		survives(redisStore(), "cut", cut),
		survives(redisStore(), "frozen", freeze),
		survives(memcachedStore(), "cut", cut),
		survives(memcachedStore(), "frozen", freeze),
		{Says: "does not keep more than 1 MB in Memcached, says it in the logs and goes on",
			Rules: []string{"R7"}, Step: 7,
			Run: onDatabase(memcachedStore().configuration, answersWhatIsTooLarge)},
	}
}

// throughAProxy puts a proxy before the store that this setting chooses.
func throughAProxy(
	store remoteStore, setting string, run func(context.Context, priceServer, *databases.TCPProxy) error,
) func(context.Context, Witness) error {
	return store.behindAProxy(func(ctx context.Context, witness Witness, proxied proxiedStore) error {
		return onPriceServer(proxied.chosenBy(setting), func(ctx context.Context, server priceServer) error {
			return run(ctx, server, proxied.proxy)
		})(ctx, witness)
	})
}

func (s priceServer) survives(
	ctx context.Context, proxy *databases.TCPProxy, silence func(*databases.TCPProxy), failureEvent string,
) error {
	address, err := s.createPrice(ctx)
	if err != nil {
		return err
	}

	if err = s.keeps(ctx, address); err != nil {
		return err
	}

	others, err := s.createPrices(ctx, 30)
	if err != nil {
		return err
	}

	silence(proxy)

	answers := errors.Join(s.answersAtOnce(ctx, others), s.answersWhileItsCacheRests(ctx, address))
	warning := logsAWarning(ctx, s.process, failureEvent)

	proxy.Restore()

	return errors.Join(
		answers, warning, eventually(ctx, "the cache", func() error { return s.keeps(ctx, address) }),
	)
}

func (s priceServer) createPrices(ctx context.Context, count int) ([]string, error) {
	addresses := make([]string, count)

	for number := range addresses {
		address, err := s.createPrice(ctx)
		if err != nil {
			return nil, err
		}

		addresses[number] = address
	}

	return addresses, nil
}

// answersAtOnce lets each worker of the server learn that the store is silent. Nobody waits for the reading of another:
// each price is asked once.
func (s priceServer) answersAtOnce(ctx context.Context, addresses []string) error {
	left := make(chan string, len(addresses))
	for _, address := range addresses {
		left <- address
	}

	return finishesWithin(silentStoreTimeout, func() error {
		var failures []error

		for _, answer := range atOnce(len(addresses), func() api.Answer { return s.client.Get(ctx, <-left) }) {
			failures = append(failures, answer.Is(http.StatusOK))
		}

		return errors.Join(failures...)
	})
}

func (s priceServer) answersWhileItsCacheRests(ctx context.Context, address string) error {
	return finishesWithin(restTimeout, func() error {
		var failures []error

		for range 5 {
			_, err := s.read(ctx, address)
			failures = append(failures, err)
		}

		return errors.Join(failures...)
	})
}

func answersWhatIsTooLarge(ctx context.Context, witness Witness, memcached *databases.Database) error {
	return onPriceServer(
		memcachedStore().settings("CACHE_STORE", memcached.Address()),
		func(ctx context.Context, server priceServer) error {
			address, err := server.createPrice(ctx)
			if err != nil {
				return err
			}

			if length := len(server.client.Get(ctx, address+"/oversized-readings").Body); length < 3_000_000 {
				return fmt.Errorf("the answer has %d bytes, expected 3000000 at least", length)
			}

			isKept, err := server.readTwice(ctx, address+"/oversized-readings")
			if err == nil && isKept {
				err = errors.New("the cache kept more than 1 MB")
			}

			return errors.Join(err, logsAWarning(ctx, server.process, "cache.failed"), server.keeps(ctx, address))
		},
	)(ctx, witness)
}
