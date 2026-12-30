package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/metrics"
	"github.com/orbelhq/conformance/program"
)

func connectionMetrics() []Check {
	return []Check{
		{Says: "says how many connections to its database are used, and how many are idle",
			Rules: []string{"O18", "O20"}, Step: 9,
			Run: onDatabase(databases.PostgreSQL(postgreSQL), countsItsConnections)},
	}
}

// countsItsConnections compares what the core says with what PostgreSQL sees, while one action keeps a connection.
func countsItsConnections(ctx context.Context, witness Witness, database *databases.Database) error {
	settings := program.Settings{"DATABASE_URL": database.Address(), "DATABASE_CONNECTIONS": "4"}

	return onServer(settings, func(ctx context.Context, server *program.Server) error {
		client := api.Client{Address: server.Address}

		address, _, err := register(ctx, client)
		if err != nil {
			return err
		}

		if err := allAnswered(atOnce(20, func() api.Answer { return client.Get(ctx, address) })); err != nil {
			return err
		}

		agreeWhenUsed := func(used float64) error {
			shown, err := readConnections(ctx, server.Metrics)

			return errors.Join(err, shown.agreeWith(ctx, database, used))
		}
		weighing := make(chan error, 1)

		go func() {
			weighing <- client.Post(ctx, address+"/weighings", `{"grams":5,"seconds":6}`).Is(http.StatusOK)
		}()

		time.Sleep(quietTime)

		return errors.Join(
			askWithin(ctx, quietTime, func() error { return agreeWhenUsed(1) }),
			<-weighing,
			askUntilRight(ctx, func() error { return agreeWhenUsed(0) }),
		)
	})(ctx, witness)
}

// shownConnections are the connections that a core says it has.
type shownConnections struct {
	idle, used float64
}

func readConnections(ctx context.Context, address string) (shownConnections, error) {
	page, err := metrics.Read(ctx, address)
	if err != nil {
		return shownConnections{}, err
	}

	idle, idleErr := page.Value("db_client_connection_count", metrics.Labels{"db_client_connection_state": "idle"})
	used, usedErr := page.Value("db_client_connection_count", metrics.Labels{"db_client_connection_state": "used"})

	return shownConnections{idle, used}, errors.Join(idleErr, usedErr)
}

func (c shownConnections) agreeWith(ctx context.Context, database *databases.Database, used float64) error {
	open, err := connectionsOf(ctx, database)
	if err == nil && (c.used != used || c.idle+c.used != float64(open)) {
		err = fmt.Errorf(
			"the core shows %g used and %g idle, expected %g used, and PostgreSQL sees %d", c.used, c.idle, used, open,
		)
	}

	return err
}
