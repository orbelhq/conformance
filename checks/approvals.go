package checks

import (
	"context"
	"errors"
	"fmt"
	"maps"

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
	return onWitnessIn(folder, onPostgreSQLProject(
		func(ctx context.Context, own project, database *databases.Database) error {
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
		}))
}
