package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/program"
)

func silentDatabases() []Check {
	start := func(change func(*databases.TCPProxy)) func(context.Context, Witness, *databases.Database) error {
		return func(ctx context.Context, witness Witness, database *databases.Database) error {
			return startsBeforeItsDatabase(ctx, witness, database, change)
		}
	}
	cut, frozen := start((*databases.TCPProxy).Cut), start((*databases.TCPProxy).Freeze)
	rules := []string{"Y2", "P10", "P17"}

	return []Check{
		{Says: "starts before its PostgreSQL, and is ready once it answers",
			Rules: rules, Step: 6, Run: onDatabase(databases.PostgreSQL(postgreSQL), cut)},
		{Says: "starts before its MySQL, and is ready once it answers",
			Rules: rules, Step: 6, Run: onDatabase(databases.MySQL(mySQL), cut)},
		{Says: "starts with a PostgreSQL that is frozen, and is ready once it answers",
			Rules: rules, Step: 6, Run: onDatabase(databases.PostgreSQL(postgreSQL), frozen)},
		{Says: "starts with a MySQL that is frozen, and is ready once it answers",
			Rules: rules, Step: 6, Run: onDatabase(databases.MySQL(mySQL), frozen)},
	}
}

// startsBeforeItsDatabase creates the tables, makes the database silent, then starts the API.
func startsBeforeItsDatabase(
	ctx context.Context, witness Witness, database *databases.Database, silence func(*databases.TCPProxy),
) error {
	return withDatabaseProxy(ctx, database, func(proxy *databases.TCPProxy, settings program.Settings) error {
		if err := (project{witness.Program, settings, witness.Program}).succeeds(ctx, program.Migrate); err != nil {
			return err
		}

		silence(proxy)

		return onServerWithoutMigrating(settings, func(ctx context.Context, server *program.Server) error {
			return becomesReady(ctx, api.Client{Address: server.Address}, proxy)
		})(ctx, witness)
	})
}

// withDatabaseProxy gives a proxy that can cut this database, and the settings of a server that goes through it.
func withDatabaseProxy(
	ctx context.Context, database *databases.Database, run func(*databases.TCPProxy, program.Settings) error,
) error {
	address, err := url.Parse(database.Address())
	if err != nil {
		return err
	}

	proxy, err := databases.NewTCPProxy(ctx, address.Host)
	if err != nil {
		return err
	}

	address.Host = proxy.HostAndPort()

	return errors.Join(run(proxy, program.Settings{"DATABASE_URL": address.String()}), proxy.Close())
}

func becomesReady(ctx context.Context, client api.Client, proxy *databases.TCPProxy) error {
	err := errors.Join(
		finishesWithin(connectionWaitTimeout+statementTimeout, func() error {
			return client.Get(ctx, "/health/ready").Is(http.StatusServiceUnavailable)
		}),
		finishesWithin(connectionWaitTimeout+statementTimeout, func() error {
			return isBusy(client.Post(ctx, parcels, parcelBody(field("label", "Books"))))
		}),
	)
	if err != nil {
		return err
	}

	proxy.Restore()

	return eventually(ctx, "the database", func() error {
		_, _, err := register(ctx, client)

		return errors.Join(isReady(ctx, client), err)
	})
}

// eventually asks until the answer is right after the return of a service, without a new start.
func eventually(ctx context.Context, service string, ask func() error) error {
	err := askUntilRight(ctx, ask)
	if err != nil {
		err = fmt.Errorf("after the return of %s: %w", service, err)
	}

	return err
}

// askUntilRight waits for what no rule limits in time: one minute is far above what is needed, and only ends the check.
func askUntilRight(ctx context.Context, ask func() error) error {
	return askWithin(ctx, time.Minute, ask)
}

func askWithin(ctx context.Context, limit time.Duration, ask func() error) error {
	opened := time.Now()

	for {
		err := ask()
		if err == nil {
			return nil
		}

		if ctx.Err() != nil || time.Since(opened) > limit {
			return fmt.Errorf("still wrong after %s: %w", time.Since(opened).Round(time.Second), err)
		}

		time.Sleep(limit / 60)
	}
}
