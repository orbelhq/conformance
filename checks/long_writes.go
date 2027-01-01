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

// writeDuration is how long the database itself takes to change a parcel, with the two triggers below.
const writeDuration = 30 * time.Second

const slowWritesOfPostgreSQL = `
CREATE FUNCTION wait_before_write() RETURNS trigger LANGUAGE plpgsql
AS 'BEGIN PERFORM pg_sleep(30); RETURN NEW; END';
CREATE TRIGGER slow_write BEFORE UPDATE ON parcels FOR EACH ROW EXECUTE FUNCTION wait_before_write();`

// A single long SLEEP of MySQL ends when its client leaves, which no real write does: these are short.
const slowWritesOfMySQL = `DELIMITER |
CREATE TRIGGER slow_write BEFORE UPDATE ON parcels FOR EACH ROW
BEGIN
	DECLARE remaining INT DEFAULT 30;
	WHILE remaining > 0 DO
		DO SLEEP(1);
		SET remaining = remaining - 1;
	END WHILE;
END|`

func longWrites() []Check {
	onPostgreSQL := slowWrite{slowWritesOfPostgreSQL, "DROP TRIGGER slow_write ON parcels;"}
	onMySQL := slowWrite{slowWritesOfMySQL, "DROP TRIGGER slow_write;"}

	return []Check{
		{Says: "ends a write of more than 10 seconds in PostgreSQL, and frees its row",
			Rules: []string{"P5"}, Step: 4, Run: onDatabase(databases.PostgreSQL(postgreSQL), onPostgreSQL.isEnded)},
		{Says: "ends a write of more than 10 seconds in MySQL, and frees its row",
			Rules: []string{"P5"}, Step: 4, Run: onDatabase(databases.MySQL(mySQL), onMySQL.isEnded)},
	}
}

// slowWrite is the SQL that makes each change of a parcel slow, and the SQL that ends this.
type slowWrite struct {
	begin string
	end   string
}

// isEnded weighs a parcel while its database is slow, then again at the usual speed.
func (w slowWrite) isEnded(ctx context.Context, witness Witness, database *databases.Database) error {
	settings := program.Settings{"DATABASE_URL": database.Address()}

	return onServer(settings, func(ctx context.Context, server *program.Server) error {
		client := api.Client{Address: server.Address}

		address, _, err := register(ctx, client)
		if err != nil {
			return err
		}

		if _, err := database.Run(ctx, w.begin); err != nil {
			return err
		}

		started := time.Now()
		if err := failsAtTheLimit(ctx, client, address); err != nil {
			return err
		}

		// The database only drops the trigger once the write is over.
		if _, err := database.Run(ctx, w.end); err != nil {
			return err
		}

		// One delay is for the answer, the other for the tool of the database.
		if freed := time.Since(started); freed > statementTimeout+2*toleratedDelay {
			return fmt.Errorf("the row was free after %s: the database went on with the write", freed)
		}

		return errors.Join(
			client.Post(ctx, address+"/weighings", `{"grams":5}`).Is(http.StatusOK),
			hasGrams(ctx, client, address, 5),
		)
	})(ctx, witness)
}

func failsAtTheLimit(ctx context.Context, client api.Client, address string) error {
	started := time.Now()
	answer := client.Post(ctx, address+"/weighings", `{"grams":1}`)
	waited := time.Since(started)

	if err := answer.Failure(); err != nil {
		return err
	}

	if answer.Status < http.StatusInternalServerError {
		return answer.Wrong("a write of %s is not ended", writeDuration)
	}

	if waited < statementTimeout-time.Second || waited > statementTimeout+toleratedDelay {
		return answer.Wrong("the write ended after %s, expected %s", waited, statementTimeout)
	}

	return nil
}
