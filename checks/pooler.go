package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/program"
)

func pooler() []Check {
	return []Check{
		{Says: "works behind PgBouncer, which gives a connection for one transaction only", Rules: []string{"P18"}, Step: 4, Run: behindAPooler(worksBehindAPooler)},
		{Says: "answers 503 after 5 seconds behind a lock, through PgBouncer too", Rules: []string{"P18", "T12"}, Step: 4, Run: behindAPooler(endsALongWait)},
	}
}

func behindAPooler(run func(context.Context, *program.Server) error) func(context.Context, Bench) error {
	return onDatabase(databases.PostgreSQL(postgreSQL).BehindPgBouncer(), func(ctx context.Context, bench Bench, database *databases.Database) error {
		return onServer(program.Settings{"DATABASE_URL": database.Address()}, run)(ctx, bench)
	})
}

// worksBehindAPooler asks for more transactions at once than the pooler has connections: they pass from one to another.
func worksBehindAPooler(ctx context.Context, server *program.Server) error {
	client := api.Client{Address: server.Address}

	address, _, err := register(ctx, client, withValues)
	if err != nil {
		return err
	}

	answers := atOnce(20, func() api.Answer { return client.Post(ctx, address+"/weighings", `{"grams":1}`) })

	weighed, err := countOf(answers, http.StatusOK)
	if err != nil {
		return err
	}

	if weighed != 20 {
		return fmt.Errorf("%d weighings of 20 were done", weighed)
	}

	return errors.Join(hasGrams(ctx, client, address, 20), client.Get(ctx, parcels+"?sender=Ada").Is(http.StatusOK))
}
