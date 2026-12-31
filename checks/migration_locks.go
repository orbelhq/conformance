package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/program"
)

// longestLock is more than the few seconds of a migration, and less than what the other program keeps.
const longestLock = 8 * time.Second

func migrationLocks() []Check {
	// These two programs read the parcels for 16 seconds: nobody can change the table before the end.
	onPostgreSQL := tableLock{"BEGIN; SELECT count(*) FROM parcels; SELECT pg_sleep(16); COMMIT;", postgreSQLSleeps}
	onMySQL := tableLock{"START TRANSACTION; SELECT count(*) FROM parcels; SELECT SLEEP(16); COMMIT;", mySQLSleeps}

	return []Check{
		{Says: "lets the callers of PostgreSQL pass while a migration waits for a table",
			Rules: []string{"P20"}, Step: 4,
			Run: onDatabase(databases.PostgreSQL(postgreSQL), migratesABusyTable(onPostgreSQL))},
		{Says: "lets the callers of MySQL pass while a migration waits for a table",
			Rules: []string{"P20"}, Step: 4, Run: onDatabase(databases.MySQL(mySQL), migratesABusyTable(onMySQL))},
	}
}

func migratesABusyTable(reader tableLock) func(context.Context, Witness, *databases.Database) error {
	return func(ctx context.Context, witness Witness, database *databases.Database) error {
		return onProjectCopy(ctx, witness, func(ctx context.Context, own project) error {
			own.settings["DATABASE_URL"] = database.Address()

			return onServer(own.settings, func(ctx context.Context, server *program.Server) error {
				client := api.Client{Address: server.Address}

				address, _, err := register(ctx, client)
				if err != nil {
					return err
				}

				return reader.runWhileLocked(
					ctx,
					database,
					func() error { return own.migratesWhileOthersRead(ctx, client, address) },
				)
			})(ctx, Witness{Program: own.program})
		})
	}
}

func (p project) migratesWhileOthersRead(ctx context.Context, client api.Client, address string) error {
	err := p.writeApproved("20990101_000000_add_note.sql", "ALTER TABLE parcels ADD COLUMN note VARCHAR(40);\n")
	if err != nil {
		return err
	}

	migrated := make(chan error, 1)
	go func() { migrated <- p.succeeds(ctx, program.Migrate) }()

	time.Sleep(2 * time.Second)

	started := time.Now()
	read := client.Get(ctx, address).Is(http.StatusOK)

	if waited := time.Since(started); waited > longestLock {
		read = errors.Join(read, fmt.Errorf("a read waited %s behind the migration", waited))
	}

	return errors.Join(read, <-migrated)
}
