package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/program"
)

func replicaOutages() []Check {
	return slices.Concat(
		onPostgreSQLAndMySQL(
			Check{Says: "opens no more connections to its replica than DATABASE_CONNECTIONS says",
				Rules: []string{"D17", "P17"}, Step: 4},
			limitsItsConnectionsToTheReplica,
		),
		onPostgreSQLAndMySQL(
			Check{Says: "answers 503 on the routes of a replica that is cut, and reads it again once it is back",
				Rules: []string{"D17", "H25"}, Step: 4},
			survivesACutReplica,
		),
		onPostgreSQLAndMySQL(
			Check{Says: "starts without its replica", Rules: []string{"D17"}, Step: 4},
			startsWithoutItsReplica,
		),
		onPostgreSQLAndMySQL(
			Check{Says: "goes on when its replica is frozen", Rules: []string{"D17", "P5"}, Step: 4},
			survivesAFrozenReplica,
		),
		[]Check{
			{Says: "refuses to start with a replica of another kind of database",
				Rules: []string{"D17"}, Step: 4,
				Run: onProjectWithDatabase(databases.PostgreSQL(postgreSQL), refusesAReplicaOfAnotherEngine)},
		},
	)
}

func survivesACutReplica(ctx context.Context, own projectWithReplica) error {
	return own.onServer(ctx, func(ctx context.Context, server *program.Server) error {
		client := api.Client{Address: server.Address}

		address, _, err := register(ctx, client)
		if err != nil {
			return err
		}

		// The replica does not have this parcel yet.
		if err := client.Get(ctx, address+"/copies").RefusesWith(http.StatusNotFound, "parcel_not_found"); err != nil {
			return err
		}

		own.proxy.Cut()

		return errors.Join(onlyReplicaRoutesAreBusy(ctx, client, address), own.recovers(ctx, client, address))
	})
}

func startsWithoutItsReplica(ctx context.Context, own projectWithReplica) error {
	own.proxy.Cut()

	return own.onServer(ctx, func(ctx context.Context, server *program.Server) error {
		client := api.Client{Address: server.Address}

		address, _, err := register(ctx, client)
		if err != nil {
			return err
		}

		return errors.Join(onlyReplicaRoutesAreBusy(ctx, client, address), own.recovers(ctx, client, address))
	})
}

// onlyReplicaRoutesAreBusy asks several times at once: a server with several workers must not miss it in one of them.
func onlyReplicaRoutesAreBusy(ctx context.Context, client api.Client, address string) error {
	for range 3 {
		refused := areBusy(atOnce(10, func() api.Answer { return client.Get(ctx, address+"/copies") }))
		if err := errors.Join(refused, readsAndWrites(ctx, client, address)); err != nil {
			return err
		}
	}

	return nil
}

func areBusy(answers []api.Answer) error {
	failures := make([]error, len(answers))
	for number, answer := range answers {
		failures[number] = isBusy(answer)
	}

	return errors.Join(failures...)
}

func isBusy(answer api.Answer) error {
	if err := answer.RefusesWith(http.StatusServiceUnavailable, "busy"); err != nil {
		return err
	}

	if answer.Headers.Get("Retry-After") == "" {
		return answer.Wrong("Retry-After is absent")
	}

	return nil
}

func readsAndWrites(ctx context.Context, client api.Client, address string) error {
	_, _, err := register(ctx, client)

	return errors.Join(err, client.Get(ctx, address).Is(http.StatusOK), isReady(ctx, client))
}

// recovers restores the proxy, and expects the late answer of the replica without a new start. No rule gives a limit to
// this recovery: one minute is far above what a server needs, and only ends the check.
func (p projectWithReplica) recovers(ctx context.Context, client api.Client, address string) error {
	const longestRecovery = time.Minute

	p.proxy.Restore()

	opened := time.Now()

	for {
		err := client.Get(ctx, address+"/copies").RefusesWith(http.StatusNotFound, "parcel_not_found")
		if err == nil {
			return nil
		}

		if ctx.Err() != nil || time.Since(opened) > longestRecovery {
			return fmt.Errorf("%s after the return of the replica: %w", time.Since(opened).Round(time.Second), err)
		}

		time.Sleep(time.Second)
	}
}

// The longest wait for a connection (P17), then the longest SQL statement (P5).
const (
	connectionWaitTimeout = 5 * time.Second
	statementTimeout      = 10 * time.Second
)

func survivesAFrozenReplica(ctx context.Context, own projectWithReplica) error {
	return own.onServer(ctx, func(ctx context.Context, server *program.Server) error {
		client := api.Client{Address: server.Address}

		address, _, err := register(ctx, client)
		if err != nil {
			return err
		}

		if err := client.Get(ctx, address+"/copies").RefusesWith(http.StatusNotFound, "parcel_not_found"); err != nil {
			return err
		}

		own.proxy.Freeze()

		refused := make(chan error, 1)
		go func() {
			refused <- finishesWithin(connectionWaitTimeout+statementTimeout, func() error {
				return areBusy(atOnce(10, func() api.Answer { return client.Get(ctx, address+"/copies") }))
			})
		}()

		var failures []error

		for range 10 {
			time.Sleep(time.Second / 2)

			failures = append(
				failures,
				finishesWithin(connectionWaitTimeout, func() error { return readsAndWrites(ctx, client, address) }),
			)
		}

		return errors.Join(append(failures, <-refused, own.recovers(ctx, client, address))...)
	})
}

func finishesWithin(limit time.Duration, run func() error) error {
	started := time.Now()

	err := run()
	if spent := time.Since(started); spent > limit {
		return errors.Join(
			err,
			fmt.Errorf("the answers took %s with a frozen replica, expected %s at most", spent.Round(time.Millisecond), limit),
		)
	}

	return err
}

// refusesAReplicaOfAnotherEngine gives a replica that only its kind makes wrong: it has every table.
func refusesAReplicaOfAnotherEngine(ctx context.Context, own project) error {
	replica, err := program.EmptySQLite(own.program.Directory, "replica.db")
	if err != nil {
		return err
	}

	if err := own.addReplica(ctx, replica); err != nil {
		return err
	}

	return startRefusal{
		own.settings,
		[]string{"DATABASE_READ_URL", "DATABASE_URL"},
	}.check(ctx, Witness{Program: own.program})
}

// limitsItsConnectionsToTheReplica freezes the replica: each connection that the server opens stays there to be
// counted.
func limitsItsConnectionsToTheReplica(ctx context.Context, own projectWithReplica) error {
	own.settings["DATABASE_CONNECTIONS"] = "3"

	return own.onServer(ctx, func(ctx context.Context, server *program.Server) error {
		client := api.Client{Address: server.Address}

		address, _, err := register(ctx, client)
		if err != nil {
			return err
		}

		own.proxy.Freeze()

		refused := make(chan error, 1)
		go func() {
			refused <- areBusy(atOnce(9, func() api.Answer { return client.Get(ctx, address+"/copies") }))
		}()

		time.Sleep(time.Second)

		return errors.Join(isWithin(own.proxy.ConnectionCount()), <-refused)
	})
}
