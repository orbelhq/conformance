package checks

import (
	"context"
	"errors"
	"os"

	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/program"
)

const brokenMigration = "20990102_000000_create_shelf_labels.sql"

func migrations() []Check {
	return []Check{
		{Says: "refuses to migrate when the folder of the tables is missing",
			Rules: []string{"G3", "L7", "L3"}, Step: 4, Run: onSQLiteProject(refusesAMissingFolder)},
		{Says: "refuses a project whose tables are for another database",
			Rules: []string{"D15"}, Step: 4, Run: onSQLiteProject(refusesAnotherDatabase)},
		{Says: "starts a project whose tables are for this database only",
			Rules: []string{"D15"}, Step: 4, Run: onSQLiteProject(startsOnItsOnlyDatabase)},
		{Says: "names a broken migration on SQLite, then goes on once it is repaired",
			Rules: []string{"L4", "L7"}, Step: 4, Run: onSQLiteProject(repairsAMigration)},
		{Says: "names a broken migration on PostgreSQL, then goes on once it is repaired",
			Rules: []string{"L4", "L7"}, Step: 4,
			Run: onProjectWithDatabase(databases.PostgreSQL(postgreSQL), repairsAMigration)},
		{Says: "names a broken migration on MySQL, then goes on once it is repaired",
			Rules: []string{"L4", "L7"}, Step: 4, Run: onProjectWithDatabase(databases.MySQL(mySQL), repairsAMigration)},
		{Says: "applies a migration that is older than the last one, and never seen",
			Rules: []string{"L4"}, Step: 4, Run: onSQLiteProject(appliesAnOlderMigration)},
		{Says: "takes on SQLite only the migrations that are for it",
			Rules: []string{"D14"}, Step: 4, Run: onSQLiteProject(choosesItsMigrations)},
		{Says: "takes on PostgreSQL only the migrations that are for it",
			Rules: []string{"D14"}, Step: 4, Run: onProjectWithDatabase(databases.PostgreSQL(postgreSQL), choosesItsMigrations)},
		{Says: "takes on MySQL only the migrations that are for it",
			Rules: []string{"D14"}, Step: 4, Run: onProjectWithDatabase(databases.MySQL(mySQL), choosesItsMigrations)},
	}
}

func refusesAMissingFolder(ctx context.Context, own project) error {
	if err := os.RemoveAll(own.migrations()); err != nil {
		return err
	}

	return own.refuses(ctx, "migrations", program.Migrate)
}

// appliesAnOlderMigration adds a row to the table of the older file, which fails when this table is absent. The same
// row a second time must fail, or the first one was not added.
func appliesAnOlderMigration(ctx context.Context, own project) error {
	const secondInsert = "20990102_000000_add_first_shelf_again.sql"

	return errors.Join(
		own.succeeds(ctx, program.Migrate),
		own.writeApproved("20200101_000000_create_shelves.sql", "CREATE TABLE shelves (name VARCHAR(40) PRIMARY KEY);\n"),
		own.succeeds(ctx, program.Migrate),
		own.writeApproved("20990101_000000_add_first_shelf.sql", "INSERT INTO shelves (name) VALUES ('first');\n"),
		own.succeeds(ctx, program.Migrate),
		own.writeApproved(secondInsert, "INSERT INTO shelves (name) VALUES ('first');\n"),
		own.refuses(ctx, secondInsert, program.Migrate),
	)
}

func refusesAnotherDatabase(ctx context.Context, own project) error {
	if err := own.moveMigrationsTo("postgresql"); err != nil {
		return err
	}

	return own.refuses(ctx, "postgresql", program.Serve)
}

func startsOnItsOnlyDatabase(ctx context.Context, own project) error {
	if err := own.moveMigrationsTo("sqlite"); err != nil {
		return err
	}

	return onServer(own.settings, storesAParcel)(ctx, Witness{Program: own.program})
}

func repairsAMigration(ctx context.Context, own project) error {
	err := errors.Join(
		own.writeApproved("20990101_000000_create_shelves.sql", "CREATE TABLE shelves (id VARCHAR(36) PRIMARY KEY);\n"),
		own.writeApproved(brokenMigration, "CREATE TABLE shelf_labels (id VARCHAR(36) PRIMARY;\n"),
	)
	if err != nil {
		return err
	}

	if err := own.refuses(ctx, brokenMigration, program.Migrate); err != nil {
		return err
	}

	if err := own.writeApproved(brokenMigration, "CREATE TABLE shelf_labels (id VARCHAR(36) PRIMARY KEY);\n"); err != nil {
		return err
	}

	// The second one has nothing left to do.
	return errors.Join(own.succeeds(ctx, program.Migrate), own.succeeds(ctx, program.Migrate))
}

// choosesItsMigrations writes a table that each database makes in its own words. The next file needs it, and the last
// one must fail because the table is there.
func choosesItsMigrations(ctx context.Context, own project) error {
	const secondCreate = "20990103_000000_create_seats_again.sql"

	err := errors.Join(
		own.writeApproved(
			"20990101_000000_create_seats.postgresql.sql",
			"CREATE TABLE seats (name VARCHAR(40), places INT4RANGE, EXCLUDE USING gist (places WITH &&));\n",
		),
		own.writeApproved(
			"20990101_000000_create_seats.mysql.sql",
			"CREATE TABLE seats (name VARCHAR(40), size ENUM('small', 'big'));\n",
		),
		own.writeApproved("20990101_000000_create_seats.sqlite.sql", "CREATE TABLE seats (name TEXT) STRICT;\n"),
		own.writeApproved("20990102_000000_add_a_seat.sql", "INSERT INTO seats (name) VALUES ('first');\n"),
		own.succeeds(ctx, program.Migrate),
		own.writeApproved(secondCreate, "CREATE TABLE seats (name VARCHAR(40));\n"),
	)

	return errors.Join(err, own.refuses(ctx, secondCreate, program.Migrate))
}
