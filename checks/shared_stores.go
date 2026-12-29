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

// sharedStores prove that the servers of a project have the same cache and the same locks.
func sharedStores() []Check {
	cache := Check{Says: "shares its cache between two servers", Rules: []string{"R4"}, Step: 7}
	lock := Check{Says: "shares its locks between two servers", Rules: []string{"R3"}, Step: 7}

	return append(
		slices.Concat(
			onTwoPriceServersInEachDatabase(cache, sharesACache),
			onTwoPriceServersInEachDatabase(lock, sharesALock),
		),
		redisStore().onTwoPriceServers("CACHE_STORE", cache, sharesACache),
		memcachedStore().onTwoPriceServers("CACHE_STORE", cache, sharesACache),
		redisStore().onTwoPriceServers("LOCK_STORE", lock, sharesALock),
	)
}

type twoPriceServersCheck func(ctx context.Context, one, other priceServer) error

// onTwoPriceServersInEachDatabase makes three checks of one.
func onTwoPriceServersInEachDatabase(check Check, run twoPriceServersCheck) []Check {
	onProject := run.onProject(nil)
	inSQLite, inPostgreSQL, inMySQL := check, check, check
	inSQLite.Says += ", in SQLite"
	inSQLite.Run = onCacheWitness(onSQLiteProject(onProject))
	inPostgreSQL.Says += ", in PostgreSQL"
	inPostgreSQL.Run = onCacheWitness(onProjectWithDatabase(databases.PostgreSQL(postgreSQL), onProject))
	inMySQL.Says += ", in MySQL"
	inMySQL.Run = onCacheWitness(onProjectWithDatabase(databases.MySQL(mySQL), onProject))

	return []Check{inSQLite, inPostgreSQL, inMySQL}
}

func (s remoteStore) onTwoPriceServers(setting string, check Check, run twoPriceServersCheck) Check {
	check.Says += ", in " + s.name
	check.Run = onDatabase(
		s.configuration,
		func(ctx context.Context, witness Witness, database *databases.Database) error {
			onProject := run.onProject(s.settings(setting, database.Address()))

			return onCacheWitness(onSQLiteProject(onProject))(ctx, witness)
		},
	)

	return check
}

// onProject starts two servers on the database of a project. The cache is there, unless these settings say otherwise.
func (c twoPriceServersCheck) onProject(settings program.Settings) func(context.Context, project) error {
	return func(ctx context.Context, own project) error {
		own.settings["CACHE_STORE"] = "database"
		maps.Copy(own.settings, settings)

		witness := Witness{Program: own.program}

		return onServer(own.settings, func(ctx context.Context, first *program.Server) error {
			return onServer(own.settings, func(ctx context.Context, second *program.Server) error {
				return c(
					ctx,
					priceServer{first, api.Client{Address: first.Address}},
					priceServer{second, api.Client{Address: second.Address}},
				)
			})(ctx, witness)
		})(ctx, witness)
	}
}

func sharesACache(ctx context.Context, one, other priceServer) error {
	address, err := one.createPrice(ctx)
	if err != nil {
		return err
	}

	kept, err := one.read(ctx, address)
	if err != nil {
		return err
	}

	shared, err := other.read(ctx, address)
	if err != nil {
		return err
	}

	if kept.Reading != shared.Reading {
		return errors.New("the second server asked the database for what the first one had kept")
	}

	changed := other.client.Post(ctx, address+"/changes", `{"amount":6}`).Is(http.StatusNoContent)

	after, err := one.read(ctx, address)
	if err == nil && after.Amount != 6 {
		err = fmt.Errorf("the first server still answers %d after the second one changed it to 6", after.Amount)
	}

	return errors.Join(changed, err)
}

func sharesALock(ctx context.Context, one, other priceServer) error {
	first := one.startImport(ctx, 3)
	refused := isBusy(other.importPrices(ctx, 0))

	return errors.Join(
		refused, (<-first).Is(http.StatusNoContent), other.importPrices(ctx, 0).Is(http.StatusNoContent),
	)
}
