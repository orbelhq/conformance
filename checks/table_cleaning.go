package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/databases"
)

const (
	// Each of these files makes the rows of one table older, by one hour or one day less than the core keeps them.
	olderKeys     = "ages/idempotency-keys.sql"
	olderLimits   = "ages/rate-limits.sql"
	olderWebhooks = "ages/received-webhooks.sql"
	// longestCleaning is two turns of the cleaning, which comes every minute, and what the machine adds.
	longestCleaning = 150 * time.Second
	cleaningLimit   = 5 * time.Minute
	// limitedContacts is how many contacts the checks count before the rows get older, and again after.
	limitedContacts = 10
)

func tableCleaning() []Check {
	return []Check{
		{Says: "erases an idempotency key after 24 hours, and not after 23, without a worker",
			Rules: []string{"P21"}, Step: 4, Limit: cleaningLimit, Run: onPostgreSQLProject(cleansKeysWithTheServer)},
		{Says: "erases a limit 24 hours after its end, and not after 22, without a worker",
			Rules: []string{"P21"}, Step: 6, Limit: cleaningLimit, Run: onPostgreSQLProject(cleansLimitsWithTheServer)},
		{Says: "erases a received webhook after 30 days, and not after 29, without a worker",
			Rules: []string{"P21", "B15"}, Step: 10, Limit: cleaningLimit,
			Run: onOrderWitness(onPostgreSQLProject(cleansWebhooksWithTheServer))},
		{Says: "erases a received webhook after 30 days, and not after 29, with the worker alone",
			Rules: []string{"P21", "B15"}, Step: 10, Limit: cleaningLimit,
			Run: onOrderWitness(onPostgreSQLProject(cleansWebhooksWithTheWorker))},
	}
}

func cleansKeysWithTheServer(ctx context.Context, own project, database *databases.Database) error {
	return own.withServer(ctx, keysInDatabase(), func(ctx context.Context, server projectServer) error {
		recent, err := server.leavesOldAndRecentKeys(ctx, database)
		if err != nil {
			return err
		}

		return errors.Join(
			server.askUntilCleaned(ctx, func() error { return rowCount{"idempotency_keys", 1, 1}.check(ctx, database) }),
			// The first answer comes back: a key that is forgotten would weigh the parcel again.
			server.client.Send(ctx, recent).Is(http.StatusOK),
			hasGrams(ctx, server.client, parcelOf(recent), 10),
		)
	})
}

func cleansLimitsWithTheServer(ctx context.Context, own project, database *databases.Database) error {
	return own.withServer(ctx, nil, func(ctx context.Context, server projectServer) error {
		if err := server.leavesOldAndRecentLimits(ctx, database); err != nil {
			return err
		}

		return server.askUntilCleaned(ctx, func() error { return hasRecentLimits(ctx, database) })
	})
}

// askUntilCleaned keeps asking for a page: the server cleans after an answer.
func (s projectServer) askUntilCleaned(ctx context.Context, isCleaned func() error) error {
	return askWithin(ctx, longestCleaning, func() error {
		return errors.Join(s.client.Get(ctx, countries+"FR").Is(http.StatusOK), isCleaned())
	})
}

// parcelOf gives the address of the parcel that this request weighs.
func parcelOf(weighing api.Request) string {
	return strings.TrimSuffix(weighing.Path, "/weighings")
}

// leavesOldAndRecentKeys leaves one key of 46 hours and one of 23 hours, and gives the request of the second one.
func (s projectServer) leavesOldAndRecentKeys(
	ctx context.Context, database *databases.Database,
) (api.Request, error) {
	address, _, err := register(ctx, s.client)
	if err != nil {
		return api.Request{}, err
	}

	recent := withKey(newIdempotencyKey(), address+"/weighings", `{"grams":5}`)
	old := withKey(newIdempotencyKey(), address+"/weighings", `{"grams":5}`)

	return recent, errors.Join(
		s.client.Send(ctx, old).Is(http.StatusOK),
		s.runSQLFile(ctx, database, olderKeys),
		s.client.Send(ctx, recent).Is(http.StatusOK),
		s.runSQLFile(ctx, database, olderKeys),
	)
}

// leavesOldAndRecentLimits leaves limits that ended 45 hours ago, and others that ended 22 hours ago.
func (s projectServer) leavesOldAndRecentLimits(ctx context.Context, database *databases.Database) error {
	return errors.Join(
		s.invitesContacts(ctx, "old"),
		s.runSQLFile(ctx, database, olderLimits),
		s.invitesContacts(ctx, "recent"),
		s.runSQLFile(ctx, database, olderLimits),
	)
}

func (s projectServer) invitesContacts(ctx context.Context, name string) error {
	var failures []error

	for number := range limitedContacts {
		contact := fmt.Sprintf(`{"contact":"%s-%d@example.com"}`, name, number)
		failures = append(failures, s.client.Post(ctx, invitations, contact).Is(http.StatusNoContent))
	}

	return errors.Join(failures...)
}

// rowCount is how many rows a table can hold.
type rowCount struct {
	table string
	least int
	most  int
}

// hasRecentLimits accepts a few rows more: a core can also count there the servers that run.
func hasRecentLimits(ctx context.Context, database *databases.Database) error {
	return rowCount{"rate_limits", limitedContacts, limitedContacts + limitedContacts/2}.check(ctx, database)
}

func (r rowCount) check(ctx context.Context, database *databases.Database) error {
	text, err := database.Run(ctx, "SELECT count(*) FROM "+r.table)
	if err != nil {
		return err
	}

	count, err := strconv.Atoi(strings.TrimSpace(text))
	if err == nil && (count < r.least || count > r.most) {
		err = fmt.Errorf("the table %s holds %d rows, expected %d to %d", r.table, count, r.least, r.most)
	}

	return err
}
