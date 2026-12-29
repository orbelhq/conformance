package checks

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/orbelhq/conformance/program"
)

func sessionStoreChanges() []Check {
	onEach := func(says string, run func(context.Context, project, sessionStores) error) []Check {
		check := Check{Says: says, Rules: []string{"J12"}, Step: 7}

		return onEachDatabaseWithAccounts(check, withSessionStores(run))
	}

	return slices.Concat(
		onEach(
			"ends every session when SESSION_STORE changes, and opens none again when it changes back",
			endsEarlierSessionsWhenTheStoreChanges,
		),
		onEach(
			"keeps the sessions when `migrate` runs again and SESSION_STORE stays the same",
			keepsSessionsWhenMigrateRunsAgain,
		),
		onEach(
			"refuses to start when SESSION_STORE changed and `migrate` did not run, and gives the command",
			refusesAChangeWithoutMigration,
		),
	)
}

// sessionStores are the settings for each store. By default, the project does not say which one it wants.
type sessionStores struct {
	byDefault program.Settings
	database  program.Settings
	redis     program.Settings
}

func withSessionStores(run func(context.Context, project, sessionStores) error) func(context.Context, project) error {
	return func(ctx context.Context, own project) error {
		return redisStore().behindAProxy(func(ctx context.Context, _ Witness, redis proxiedStore) error {
			stores := sessionStores{redis.chosenBy(), redis.chosenBy(), redis.chosenBy("SESSION_STORE")}
			stores.database["SESSION_STORE"] = "database"

			return run(ctx, own, stores)
		})(ctx, Witness{Program: own.program})
	}
}

// createMemberOn migrates, starts a server with this store, and creates its first user, who signs in.
func (p project) createMemberOn(ctx context.Context, store program.Settings) (user, error) {
	var signedIn user

	err := withAccountServer(store, withMember(func(_ context.Context, _ accountServer, member user) error {
		signedIn = member

		return nil
	}))(ctx, p)

	return signedIn, err
}

func endsEarlierSessionsWhenTheStoreChanges(ctx context.Context, own project, stores sessionStores) error {
	member, err := own.createMemberOn(ctx, stores.database)
	if err != nil {
		return err
	}

	opened := []user{member}

	for number, store := range []program.Settings{stores.redis, stores.database, stores.redis} {
		err := withAccountServer(store, func(ctx context.Context, server accountServer) error {
			again, err := server.endsSessionsAndOpensOne(ctx, opened)
			opened = append(opened, again)

			return err
		})(ctx, own)
		if err != nil {
			return fmt.Errorf("after change %d of SESSION_STORE: %w", number+1, err)
		}
	}

	return nil
}

// endsSessionsAndOpensOne expects that these sessions of one user are over, and gives a new one.
func (s accountServer) endsSessionsAndOpensOne(ctx context.Context, opened []user) (user, error) {
	var failures []error

	for _, session := range opened {
		session.client = s.client
		failures = append(failures, session.isSignedOut(ctx))
	}

	member := opened[0]
	member.client = s.client
	again, err := member.openSession(ctx)

	return again, errors.Join(append(failures, err, again.isSignedIn(ctx))...)
}

func keepsSessionsWhenMigrateRunsAgain(ctx context.Context, own project, stores sessionStores) error {
	member, err := own.createMemberOn(ctx, stores.byDefault)
	if err != nil {
		return err
	}

	if err = withAccountServer(stores.database, member.staysSignedIn)(ctx, own); err != nil {
		return fmt.Errorf("in the database: %w", err)
	}

	var again user

	err = withAccountServer(stores.redis, func(ctx context.Context, server accountServer) error {
		again, err = server.endsSessionsAndOpensOne(ctx, []user{member})

		return err
	})(ctx, own)
	if err != nil {
		return err
	}

	if err = withAccountServer(stores.redis, again.staysSignedIn)(ctx, own); err != nil {
		return fmt.Errorf("in Redis: %w", err)
	}

	return nil
}

func (u user) staysSignedIn(ctx context.Context, server accountServer) error {
	u.client = server.client

	return u.isSignedIn(ctx)
}

func refusesAChangeWithoutMigration(ctx context.Context, own project, stores sessionStores) error {
	from := func(before, after program.Settings) error {
		started := withAccountServer(before, func(context.Context, accountServer) error { return nil })(ctx, own)
		if started != nil {
			return started
		}

		own.settings["SESSION_STORE"] = after["SESSION_STORE"]
		refusal := startRefusal{own.settings, []string{"SESSION_STORE", "orbel migrate"}}

		return refusal.check(ctx, Witness{Program: own.program})
	}

	return errors.Join(from(stores.database, stores.redis), from(stores.redis, stores.database))
}
