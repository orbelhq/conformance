package checks

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/program"
)

func coreTables() []Check {
	return []Check{
		{Says: "creates no table that is not in the migrations of the project",
			Rules: []string{"K18", "L4"}, Step: 4,
			Run: onDatabase(databases.PostgreSQL(postgreSQL), createsOnlyTheTablesOfTheProject)},
		{Says: "refuses to start without a table that every project has",
			Rules: []string{"K18"}, Step: 4, Run: refusesWithoutCommonTables},
		{Says: "refuses to start without the table of the features, and gives the command that writes it",
			Rules: []string{"K18", "E13"}, Step: 4,
			Run: refusesWithoutMigrationOf("feature_flags", startRefusal{says: []string{"orbel add feature-flags"}})},
		{Says: "refuses to start without the table of the idempotency keys, and gives the command that writes it",
			Rules: []string{"K18", "H10"}, Step: 4,
			Run: refusesWithoutMigrationOf(
				"idempotency_keys", startRefusal{keysInDatabase(), []string{"orbel add idempotency"}},
			)},
		{Says: "starts without the table of the idempotency keys when the project does not keep them",
			Rules: []string{"K18", "H10"}, Step: 4, Run: onSQLiteProject(startsWithoutIdempotencyMigration)},
		{Says: "refuses to start without a table of the sessions, and gives the command that writes it",
			Rules: []string{"K18", "J17"}, Step: 6, Run: onAccountWitness(refusesWithoutSessionTables)},
	}
}

func refusesWithoutCommonTables(ctx context.Context, witness Witness) error {
	return checkEach(map[string]string{
		"the limits":                "rate_limits",
		"the locks":                 "locks",
		"the locks of transactions": "transaction_locks",
		"the scheduled tasks":       "scheduled_tasks",
	}, func(table string) error {
		return refusesWithoutMigrationOf(table, startRefusal{says: []string{"migrations", "orbel "}})(ctx, witness)
	})
}

func createsOnlyTheTablesOfTheProject(ctx context.Context, witness Witness, database *databases.Database) error {
	return onServer(
		program.Settings{"DATABASE_URL": database.Address()},
		func(ctx context.Context, server *program.Server) error {
			if err := storesAParcel(ctx, server); err != nil {
				return err
			}

			listed, err := database.Run(ctx, "SELECT tablename FROM pg_tables WHERE schemaname NOT LIKE 'pg!_%' ESCAPE '!' "+
				"AND schemaname <> 'information_schema'")
			if err != nil {
				return err
			}

			return areInMigrations(witness.Program.Directory, strings.Fields(listed))
		},
	)(ctx, witness)
}

// areInMigrations accepts one more table, `migrations`, where the core keeps the list of the files that it applied.
func areInMigrations(directory string, tables []string) error {
	files, err := filepath.Glob(filepath.Join(directory, "migrations", "*.sql"))
	if err != nil {
		return err
	}

	created := []string{"migrations"}
	name := regexp.MustCompile("(?i)CREATE TABLE (?:IF NOT EXISTS )?[\"`]?(\\w+)")

	for _, file := range files {
		sql, err := fs.ReadFile(os.DirFS(filepath.Dir(file)), filepath.Base(file))
		if err != nil {
			return err
		}

		for _, found := range name.FindAllStringSubmatch(string(sql), -1) {
			created = append(created, found[1])
		}
	}

	if !slices.Contains(tables, "parcels") {
		return fmt.Errorf("the table parcels is not in the database: %q", tables)
	}

	for _, table := range tables {
		if !slices.Contains(created, table) {
			return fmt.Errorf("no file of migrations/ creates the table %s", table)
		}
	}

	return nil
}

// refusesWithoutMigrationOf creates the tables, takes the file of one away from the project, then starts it.
func refusesWithoutMigrationOf(table string, refusal startRefusal) func(context.Context, Witness) error {
	return onSQLiteProject(func(ctx context.Context, own project) error {
		maps.Copy(own.settings, refusal.settings)
		refusal.settings = own.settings

		if err := errors.Join(own.succeeds(ctx, program.Migrate), own.removeMigrationOf(table)); err != nil {
			return err
		}

		return refusal.check(ctx, Witness{Program: own.program})
	})
}

// removeMigrationOf takes away the only file whose name ends with the one of the table.
func (p project) removeMigrationOf(table string) error {
	files, err := filepath.Glob(filepath.Join(p.migrations(), "*_create_"+table+".sql"))
	if err != nil {
		return err
	}

	if len(files) != 1 {
		return fmt.Errorf("expected one file for the table %s in migrations/, found %q", table, files)
	}

	return os.Remove(files[0])
}

func startsWithoutIdempotencyMigration(ctx context.Context, own project) error {
	if err := own.removeMigrationOf("idempotency_keys"); err != nil {
		return err
	}

	return onServer(own.settings, func(ctx context.Context, server *program.Server) error {
		return isReady(ctx, api.Client{Address: server.Address})
	})(ctx, Witness{Program: own.program})
}

func refusesWithoutSessionTables(ctx context.Context, witness Witness) error {
	return checkEach(map[string]string{
		"the sessions":    "user_sessions",
		"the revocations": "session_revocations",
	}, func(table string) error {
		settings := program.Settings{"ENCRYPTION_KEY": encryptionKey("a")}

		return refusesWithoutMigrationOf(table, startRefusal{settings, []string{"orbel add auth"}})(ctx, witness)
	})
}
