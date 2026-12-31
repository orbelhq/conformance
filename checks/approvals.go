package checks

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"strings"

	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/program"
)

func approvals() []Check {
	return []Check{
		{Says: "creates the tables in production when the code is the one that was approved",
			Rules: []string{"G10"}, Step: 13,
			Run: onWitnessIn("approvals/approved-code", onPostgreSQLProject(createsTheTables))},
		{Says: "creates no table in production when the code changed after it was approved, and says what to run",
			Rules: []string{"G10", "L7"}, Step: 13, Run: refusesUnapprovedCode("approvals/changed-code")},
		{Says: "creates no table in production when nobody approved the code, and says what to run",
			Rules: []string{"G10", "L7"}, Step: 13, Run: refusesUnapprovedCode("approvals/never-approved")},
		{Says: "creates no table in production when nobody approved one of the migrations, and says what to run",
			Rules: []string{"G10", "L7"}, Step: 13, Run: refusesUnapprovedMigrations(addsAMigration)},
		{Says: "creates no table in production when a migration changed after it was approved, and says what to run",
			Rules: []string{"G10", "L7"}, Step: 13, Run: refusesUnapprovedMigrations(changesAMigration)},
	}
}

func createsTheTables(ctx context.Context, own project, database *databases.Database) error {
	err := own.succeeds(ctx, program.Migrate)
	tables, tablesErr := listTables(ctx, database)

	if err = errors.Join(err, tablesErr); err == nil && tables == "" {
		err = errors.New("`migrate` created no table, as if all was well")
	}

	return err
}

func listTables(ctx context.Context, database *databases.Database) (string, error) {
	return database.Run(ctx, "SELECT tablename FROM pg_tables WHERE schemaname = 'public'")
}

// refusesUnapprovedCode also creates the tables on the machine of a developer: nothing else is wrong in this project.
func refusesUnapprovedCode(folder string) func(context.Context, Witness) error {
	return onWitnessIn(folder, onPostgreSQLProject(createsTablesOnlyForADeveloper))
}

func createsTablesOnlyForADeveloper(ctx context.Context, own project, database *databases.Database) error {
	err := own.refuses(ctx, "orbel approve", program.Migrate)
	tables, tablesErr := listTables(ctx, database)

	if err = errors.Join(err, tablesErr); err != nil {
		return err
	}

	if tables != "" {
		return fmt.Errorf("the refused command created tables: %s", tables)
	}

	maps.Copy(own.settings, onDeveloperMachine())

	return createsTheTables(ctx, own, database)
}

// refusesUnapprovedMigrations changes the migrations of a project whose code is approved.
func refusesUnapprovedMigrations(change func(project) error) func(context.Context, Witness) error {
	return onWitnessIn("approvals/approved-code", onPostgreSQLProject(
		func(ctx context.Context, own project, database *databases.Database) error {
			if err := change(own); err != nil {
				return err
			}

			return createsTablesOnlyForADeveloper(ctx, own, database)
		}))
}

func addsAMigration(own project) error {
	return own.writeWithoutApproval(
		"20990101_000000_create_shelves.sql", "CREATE TABLE shelves (name VARCHAR(40) PRIMARY KEY);\n",
	)
}

// changesAMigration only changes the ends of the lines of the first migration: its bytes are what was approved.
func changesAMigration(own project) error {
	folder := os.DirFS(own.migrations())

	files, err := fs.Glob(folder, "*.sql")
	if err != nil || len(files) == 0 {
		return errors.Join(err, errors.New("the project has no migration to change"))
	}

	sql, err := fs.ReadFile(folder, files[0])
	if err != nil {
		return err
	}

	return own.writeWithoutApproval(files[0], strings.ReplaceAll(string(sql), "\n", "\r\n"))
}
