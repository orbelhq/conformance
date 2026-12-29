package checks

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/program"
)

// The other program keeps the parcels until 3 seconds after the core starts to wait for them.
const keepsUntilSomebodyWaits = `BEGIN;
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
		{Says: "measures its statements, under the names of OpenTelemetry", Rules: []string{"P19"}, Step: 9, Run: measuresStatements},
		{Says: "writes a slow statement in the logs, without its values", Rules: []string{"P19", "O6"}, Step: 4, Run: onDatabase(databases.PostgreSQL(postgreSQL), writesASlowStatement)},
	}
}

func measuresStatements(ctx context.Context, bench Bench) error {
	if _, _, err := register(ctx, bench.API()); err != nil {
		return err
	}

	answer := api.Client{Address: bench.Server.Metrics}.Get(ctx, "/metrics")
	if err := answer.Is(http.StatusOK); err != nil {
		return err
	}

	for line := range strings.Lines(answer.Body) {
		isMeasure := strings.HasPrefix(line, "db_client_operation_duration_seconds_count{")
		if isMeasure && strings.Contains(line, `db_operation_name="INSERT"`) && strings.Contains(line, "db_system_name=") {
			return nil
		}
	}

	return answer.Wrong("no db_client_operation_duration_seconds for an INSERT")
}

// writesASlowStatement makes the core wait for a parcel that another program keeps.
func writesASlowStatement(ctx context.Context, bench Bench, database *databases.Database) error {
	return onServer(program.Settings{"DATABASE_URL": database.Address()}, func(ctx context.Context, server *program.Server) error {
		client := api.Client{Address: server.Address}

		address, parcel, err := register(ctx, client)
		if err != nil {
			return err
		}

		writer := occupation{keepsUntilSomebodyWaits, postgreSQLSleeps}

		return writer.during(ctx, database, func() error {
			answer := client.Post(ctx, address+"/weighings", `{"grams":1}`)
			if err := answer.Is(http.StatusOK); err != nil {
				return err
			}

			lines, err := server.Output.Of(ctx, answer.RequestID)
			if err != nil {
				return err
			}

			return namesAStatement(lines, parcel)
		})
	})(ctx, bench)
}

func namesAStatement(lines []program.Line, parcel parcelView) error {
	for _, line := range lines {
		statement, isStatement := line["db.query.text"].(string)
		if !isStatement || !strings.Contains(statement, "parcels") {
			continue
		}

		if written := fmt.Sprint(line); strings.Contains(written, parcel.TrackingNumber) || strings.Contains(statement, parcel.ID) {
			return fmt.Errorf("the slow statement shows a value: %s", statement)
		}

		return nil
	}

	return fmt.Errorf("no line of the request has the slow statement in db.query.text: %v", lines)
}
