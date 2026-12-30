package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/metrics"
	"github.com/orbelhq/conformance/program"
)

// longWait is what the core waits at least: the other program sleeps for 3 seconds.
const longWait = 2900 * time.Millisecond

// The other program keeps the parcels until 3 seconds after the core starts to wait for them.
const lockParcelsSQL = `BEGIN;
SELECT id FROM parcels FOR UPDATE;
DO $$ BEGIN
	FOR turn IN 1..600 LOOP
		EXIT WHEN EXISTS (SELECT 1 FROM pg_locks WHERE NOT granted);
		PERFORM pg_sleep(0.05);
	END LOOP;
	PERFORM pg_sleep(3);
END $$;
COMMIT;`

func slowQueries() []Check {
	return []Check{
		{Says: "measures its statements, under the names of OpenTelemetry",
			Rules: []string{"P19", "O18"}, Step: 9, Run: measuresStatements},
		{Says: "writes a statement of 500 ms or more in the logs, without its values, and no fast one",
			Rules: []string{"P19", "O6"}, Step: 4, Run: onDatabase(databases.PostgreSQL(postgreSQL), writesASlowStatement)},
	}
}

func measuresStatements(ctx context.Context, witness Witness) error {
	if _, _, err := register(ctx, witness.API()); err != nil {
		return err
	}

	page, err := metrics.Read(ctx, witness.Server.Metrics)
	if err != nil {
		return err
	}

	const duration = "db_client_operation_duration_seconds"

	inserts := metrics.Labels{"db_operation_name": "INSERT"}

	written := page.All(duration+"_count", inserts)
	if !slices.ContainsFunc(written, func(one metrics.Series) bool {
		return one.Value > 0 && one.Labels["db_system_name"] != ""
	}) {
		return errors.New("no " + duration + " for an INSERT")
	}

	return errors.Join(
		hasDatabaseBuckets(page, duration, inserts),
		hasDatabaseBuckets(page, "db_client_connection_wait_time_seconds", nil),
	)
}

// writesASlowStatement makes the core wait for a parcel that another program keeps.
func writesASlowStatement(ctx context.Context, witness Witness, database *databases.Database) error {
	return onServer(
		program.Settings{"DATABASE_URL": database.Address()},
		func(ctx context.Context, server *program.Server) error {
			client := api.Client{Address: server.Address}

			created := client.Post(ctx, parcels, parcelBody(field("label", "Books")))

			var parcel parcelView
			if err := created.Read(http.StatusCreated, &parcel); err != nil {
				return err
			}

			if err := saysNothingSlow(ctx, server, created.RequestID); err != nil {
				return err
			}

			address := parcels + "/" + parcel.ID
			lock := tableLock{lockParcelsSQL, postgreSQLSleeps}

			return lock.runWhileLocked(ctx, database, func() error {
				answer := client.Post(ctx, address+"/weighings", `{"grams":1}`)
				if err := answer.Is(http.StatusOK); err != nil {
					return err
				}

				lines, err := server.Output.WaitForRequestLines(ctx, answer.RequestID)
				if err != nil {
					return err
				}

				return tellsTheStatement(slowIn(lines), parcel)
			})
		},
	)(ctx, witness)
}

func saysNothingSlow(ctx context.Context, server *program.Server, requestID string) error {
	lines, err := server.Output.WaitForRequestLines(ctx, requestID)
	if err != nil {
		return err
	}

	if found := slowIn(lines); len(found) != 0 {
		return fmt.Errorf("a fast statement is written as a slow one: %v", found)
	}

	return nil
}

func slowIn(lines []program.Line) []program.Line {
	return slices.DeleteFunc(lines, func(line program.Line) bool { return line["event.name"] != "database.slow" })
}

func tellsTheStatement(slow []program.Line, parcel parcelView) error {
	if len(slow) != 1 {
		return fmt.Errorf("%d lines say database.slow, expected 1: %v", len(slow), slow)
	}

	line := slow[0]
	if line["level"] != "warn" {
		return fmt.Errorf("the slow statement is not at the level warn: %v", line)
	}

	if statement, isText := line["db.query.text"].(string); !isText || !strings.Contains(statement, "parcels") {
		return fmt.Errorf("db.query.text does not hold the statement: %v", line)
	}

	if spent, isNumber := line["duration_ms"].(float64); !isNumber || spent < longWait.Seconds()*1000 {
		return fmt.Errorf("duration_ms is %v, expected %s or more", line["duration_ms"], longWait)
	}

	if written := fmt.Sprint(line); strings.Contains(written, parcel.TrackingNumber) ||
		strings.Contains(written, parcel.ID) {
		return fmt.Errorf("the slow statement shows a value: %v", line)
	}

	return nil
}
