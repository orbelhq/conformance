package checks

import (
	"context"
	"errors"
	"maps"
	"net/url"

	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/program"
)

// addReplica gives the project a second database, with the same tables. Nothing sends it what the main one stores.
func (p project) addReplica(ctx context.Context, address string) error {
	main := p.settings["DATABASE_URL"]

	p.settings["DATABASE_URL"] = address
	if err := p.succeeds(ctx, program.Migrate); err != nil {
		return err
	}

	p.settings["DATABASE_URL"] = main
	p.settings["DATABASE_REPLICA_URL"] = address

	return nil
}

// withSQLiteReplica gives the project a second empty database as its replica: it never has what the main one stored.
// The settings are for `migrate` too, which refuses to run without those that the project needs (L9).
func withSQLiteReplica(
	settings program.Settings, run func(context.Context, project) error,
) func(context.Context, project) error {
	return func(ctx context.Context, own project) error {
		replica, err := program.EmptySQLite(own.program.Directory, "replica.db")
		if err != nil {
			return err
		}

		maps.Copy(own.settings, settings)

		if err := own.addReplica(ctx, replica); err != nil {
			return err
		}

		return run(ctx, own)
	}
}

// projectWithReplica reads its replica through a proxy, which can cut it. The replica never receives what the main
// database stores: it is always late.
type projectWithReplica struct {
	project

	proxy *databases.TCPProxy
}

// onPostgreSQLAndMySQL makes two checks of one, on PostgreSQL and on MySQL: SQLite has no server to cut.
func onPostgreSQLAndMySQL(check Check, run func(context.Context, projectWithReplica) error) []Check {
	onPostgreSQL, onMySQL := check, check
	onPostgreSQL.Says += ", on PostgreSQL"
	onPostgreSQL.Run = onProjectWithReplica(databases.PostgreSQL(postgreSQL), run)
	onMySQL.Says += ", on MySQL"
	onMySQL.Run = onProjectWithReplica(databases.MySQL(mySQL), run)

	return []Check{onPostgreSQL, onMySQL}
}

func onProjectWithReplica(
	configuration databases.Configuration,
	run func(context.Context, projectWithReplica) error,
) func(context.Context, Witness) error {
	return onDatabase(configuration, func(ctx context.Context, witness Witness, database *databases.Database) error {
		if _, err := database.Run(ctx, "CREATE DATABASE replica;"); err != nil {
			return err
		}

		replica, err := url.Parse(database.Address())
		if err != nil {
			return err
		}

		proxy, err := databases.NewTCPProxy(ctx, replica.Host)
		if err != nil {
			return err
		}

		replica.Host, replica.Path = proxy.HostAndPort(), "/replica"

		return errors.Join(onProjectCopy(ctx, witness, func(ctx context.Context, own project) error {
			own.settings["DATABASE_URL"] = database.Address()

			if err := own.addReplica(ctx, replica.String()); err != nil {
				return err
			}

			return run(ctx, projectWithReplica{own, proxy})
		}), proxy.Close())
	})
}

func (p projectWithReplica) onServer(ctx context.Context, run func(context.Context, *program.Server) error) error {
	return onServer(p.settings, run)(ctx, Witness{Program: p.program})
}
