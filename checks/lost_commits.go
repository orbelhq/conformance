package checks

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/program"
)

// slowCommits makes PostgreSQL wait 3 seconds inside of the COMMIT of an action that changed a parcel.
const slowCommits = `
CREATE FUNCTION wait_before_commit() RETURNS trigger LANGUAGE plpgsql
AS 'BEGIN PERFORM pg_sleep(3); RETURN NULL; END';
CREATE CONSTRAINT TRIGGER slow_commit AFTER UPDATE ON parcels
DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION wait_before_commit();`

const usualCommits = "DROP TRIGGER slow_commit ON parcels;"

// longestCommitStart is short, so that the check looks often: the commit lasts 3 seconds.
const longestCommitStart = 6 * time.Second

func lostCommits() []Check {
	return []Check{
		{Says: "answers 503 when the database is cut during the commit, then gives the kept answer to the same key",
			Rules: []string{"T2", "T11", "H10", "P17"}, Step: 4,
			Run: onDatabase(databases.PostgreSQL(postgreSQL), findsTheAnswerInTheDatabase)},
		{Says: "refuses the same key with 409 when the database is cut during the commit, with the keys in Redis",
			Rules: []string{"T2", "T11", "H10", "P17"}, Step: 7,
			Run: redisStore().behindAProxy(func(ctx context.Context, witness Witness, redis proxiedStore) error {
				return onDatabase(databases.PostgreSQL(postgreSQL), refusesAnUnknownResult(redis))(ctx, witness)
			})},
	}
}

func findsTheAnswerInTheDatabase(ctx context.Context, witness Witness, database *databases.Database) error {
	return afterALostCommit(keysInDatabase(), func(ctx context.Context, client api.Client, sent api.Request) error {
		var kept parcelView

		err := client.Send(ctx, sent).Read(http.StatusOK, &kept)
		if err == nil && kept.Grams != 5 {
			err = fmt.Errorf("the kept answer says %d grams, expected 5", kept.Grams)
		}

		return errors.Join(err, hasGrams(ctx, client, parcelOf(sent), 5))
	})(ctx, witness, database)
}

func refusesAnUnknownResult(redis proxiedStore) func(context.Context, Witness, *databases.Database) error {
	return afterALostCommit(
		redis.chosenBy("IDEMPOTENCY_STORE"),
		func(ctx context.Context, client api.Client, sent api.Request) error {
			refused := client.Send(ctx, sent)
			err := refused.RefusesWith(http.StatusConflict, "idempotency_result_unknown")

			if wait := refused.Headers.Get("Retry-After"); err == nil && wait != "" {
				err = refused.Wrong("Retry-After is %q, expected none: the same key never works again", wait)
			}

			again := withKey(newIdempotencyKey(), sent.Path, sent.Body)

			return errors.Join(
				err,
				hasGrams(ctx, client, parcelOf(sent), 5),
				client.Send(ctx, again).Is(http.StatusOK),
				hasGrams(ctx, client, parcelOf(sent), 10),
			)
		},
	)
}

// afterALostCommit weighs a parcel, and cuts the database while it commits: the parcel is weighed, and the core cannot
// know it. The check then receives the request that was sent.
func afterALostCommit(
	settings program.Settings, run func(context.Context, api.Client, api.Request) error,
) func(context.Context, Witness, *databases.Database) error {
	return func(ctx context.Context, witness Witness, database *databases.Database) error {
		return withDatabaseProxy(ctx, database, func(proxy *databases.TCPProxy, own program.Settings) error {
			maps.Copy(own, settings)

			return onServer(own, func(ctx context.Context, server *program.Server) error {
				client := api.Client{Address: server.Address}

				sent, err := losesACommit(ctx, client, cutDatabase{database, proxy})
				if err != nil {
					return err
				}

				return run(ctx, client, sent)
			})(ctx, witness)
		})
	}
}

// cutDatabase is a database, and the proxy that can cut it.
type cutDatabase struct {
	database *databases.Database
	proxy    *databases.TCPProxy
}

func isCommitting(ctx context.Context, database *databases.Database) error {
	count, err := database.Run(ctx, postgreSQLSleeps)
	if err == nil && count != "1" {
		err = fmt.Errorf("%s transactions are in their commit, expected 1", count)
	}

	return err
}

func losesACommit(ctx context.Context, client api.Client, cut cutDatabase) (api.Request, error) {
	address, _, err := register(ctx, client)
	if err != nil {
		return api.Request{}, err
	}

	if _, err = cut.database.Run(ctx, slowCommits); err != nil {
		return api.Request{}, err
	}

	weighing := withKey(newIdempotencyKey(), address+"/weighings", `{"grams":5}`)
	answered := make(chan api.Answer, 1)

	go func() { answered <- client.Send(ctx, weighing) }()

	err = askWithin(ctx, longestCommitStart, func() error { return isCommitting(ctx, cut.database) })

	// The commit loses its connection, and nothing else: a core that does the action again can reach the database.
	cut.proxy.Cut()
	cut.proxy.Restore()

	err = errors.Join(err, isBusy(<-answered))

	// The trigger can only go once the commit has ended.
	_, usualErr := cut.database.Run(ctx, usualCommits)

	return weighing, errors.Join(
		err, usualErr,
		eventually(ctx, "the database", func() error { return hasGrams(ctx, client, address, 5) }),
	)
}
