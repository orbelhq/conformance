package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/program"
)

func connections() []Check {
	return []Check{
		{Says: "opens no more connections than DATABASE_CONNECTIONS says",
			Rules: []string{"P17"}, Step: 4, Run: onDatabase(databases.PostgreSQL(postgreSQL), limitsItsConnections)},
		{Says: "answers 503 after 5 seconds without a free connection",
			Rules: []string{"P17"}, Step: 4,
			Run: onServer(program.Settings{"DATABASE_CONNECTIONS": "1"}, endsTheWaitForAConnection)},
		{Says: "keeps its connections when the callers leave and the actions fail",
			Rules: []string{"M6"}, Step: 4, Run: onServer(program.Settings{"DATABASE_CONNECTIONS": "2"}, keepsItsConnections)},
		{Says: "refuses to start with a wrong DATABASE_CONNECTIONS or DATABASE_REPLICA_URL",
			Rules: []string{"D17", "P2", "P17"}, Step: 4,
			Run: refusesEachWith(misplacedValue, "DATABASE_CONNECTIONS", "DATABASE_REPLICA_URL")},
	}
}

func limitsItsConnections(ctx context.Context, witness Witness, database *databases.Database) error {
	settings := program.Settings{"DATABASE_URL": database.Address(), "DATABASE_CONNECTIONS": "3"}

	return onServer(settings, func(ctx context.Context, server *program.Server) error {
		client := api.Client{Address: server.Address}

		// A server that keeps one connection for the reads and one for the writes has twice too many.
		written := atOnce(6, func() api.Answer { return client.Post(ctx, parcels, parcelBody(field("label", "Books"))) })
		if _, err := countOf(written, http.StatusCreated); err != nil {
			return err
		}

		answered := make(chan []api.Answer, 1)
		go func() {
			answered <- atOnce(9, func() api.Answer { return client.Get(ctx, parcelCounts+"?sender=Ada&seconds=1") })
		}()

		most := 0

		for {
			open, err := connectionsOf(ctx, database)
			if err != nil {
				return errors.Join(err, allAnswered(<-answered))
			}

			most = max(most, open)

			select {
			case answers := <-answered:
				return errors.Join(allAnswered(answers), isWithin(most))
			case <-time.After(time.Second / 10):
			}
		}
	})(ctx, witness)
}

func allAnswered(answers []api.Answer) error {
	_, err := countOf(answers, http.StatusOK)

	return err
}

func isWithin(most int) error {
	if most < 1 || most > 3 {
		return fmt.Errorf("the server has %d connections, expected 1 to 3", most)
	}

	return nil
}

// connectionsOf leaves out psql: the suite, and the watch of the container, look at the database with it.
func connectionsOf(ctx context.Context, database *databases.Database) (int, error) {
	open, err := database.Run(
		ctx,
		"SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND application_name <> 'psql';",
	)
	if err != nil {
		return 0, err
	}

	return strconv.Atoi(open)
}

// endsTheWaitForAConnection keeps the only connection in a transaction, and asks for something else.
func endsTheWaitForAConnection(ctx context.Context, server *program.Server) error {
	client := api.Client{Address: server.Address}

	address, _, err := register(ctx, client)
	if err != nil {
		return err
	}

	holder := make(chan error, 1)

	go func() {
		holder <- client.Post(ctx, address+"/weighings", `{"grams":5,"seconds":12}`).Is(http.StatusOK)
	}()

	time.Sleep(time.Second)

	return errors.Join(
		refusesAsBusyAfterFiveSeconds(func() api.Answer { return client.Get(ctx, address) }),
		<-holder,
		hasGrams(ctx, client, address, 5),
	)
}

func keepsItsConnections(ctx context.Context, server *program.Server) error {
	client := api.Client{Address: server.Address}

	address, _, err := register(ctx, client)
	if err != nil {
		return err
	}

	for range 6 {
		impatient, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
		left := client.Post(impatient, address+"/weighings", `{"grams":1,"seconds":1}`)

		cancel()

		if left.Failure() == nil {
			return left.Wrong("the answer came before the end of the action")
		}

		answer := client.Post(ctx, address+"/breakages", "")
		if err := answer.RefusesWith(http.StatusInternalServerError, "internal"); err != nil {
			return err
		}
	}

	return hasGrams(ctx, client, address, 6)
}
