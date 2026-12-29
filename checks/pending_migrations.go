package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/program"
)

func pendingMigrations() []Check {
	return []Check{
		{Says: "creates no table when it starts, and is ready once they are created",
			Rules: []string{"P10", "D16"}, Step: 4,
			Run: onDatabase(databases.PostgreSQL(postgreSQL), waitsForItsTables)},
		{Says: "is not ready while a migration waits",
			Rules: []string{"P10"}, Step: 4, Run: onSQLiteProject(waitsForAMigration)},
	}
}

func waitsForItsTables(ctx context.Context, witness Witness, database *databases.Database) error {
	own := project{witness.Program, program.Settings{"DATABASE_URL": database.Address()}}

	return onServerWithoutMigrating(own.settings, func(ctx context.Context, server *program.Server) error {
		client := api.Client{Address: server.Address}
		if err := client.Get(ctx, "/health/ready").Is(http.StatusServiceUnavailable); err != nil {
			return err
		}

		created, err := database.Run(ctx, "SELECT tablename FROM pg_tables WHERE schemaname = 'public'")
		if err == nil && created != "" {
			err = fmt.Errorf("the start created tables: %s", created)
		}

		return errors.Join(err, own.succeeds(ctx, program.Migrate), isReady(ctx, client))
	})(ctx, witness)
}

func waitsForAMigration(ctx context.Context, own project) error {
	err := errors.Join(
		own.succeeds(ctx, program.Migrate),
		own.write("20990101_000000_create_shelves.sql", "CREATE TABLE shelves (name VARCHAR(40) PRIMARY KEY);\n"),
	)
	if err != nil {
		return err
	}

	return onServerWithoutMigrating(own.settings, func(ctx context.Context, server *program.Server) error {
		client := api.Client{Address: server.Address}

		return errors.Join(
			client.Get(ctx, "/health/ready").RefusesWith(http.StatusServiceUnavailable, "migration_pending"),
			own.succeeds(ctx, program.Migrate),
			isReady(ctx, client),
		)
	})(ctx, Witness{Program: own.program})
}
