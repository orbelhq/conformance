package checks

import (
	"context"
	"errors"
	"time"

	"github.com/orbelhq/conformance/databases"
)

func cleansWebhooksWithTheServer(ctx context.Context, own project, database *databases.Database) error {
	return own.withServer(ctx, webhookSecrets(), func(ctx context.Context, server projectServer) error {
		kept, err := server.leavesOldAndRecentWebhooks(ctx, database)
		if err != nil {
			return err
		}

		return errors.Join(
			own.runSQLFile(ctx, database, olderWebhooks),
			askWithin(ctx, longestCleaning, func() error {
				return errors.Join(kept.isDone(ctx, server), hasOneWebhook(ctx, database))
			}),
			kept.isDoneOnce(ctx, server),
		)
	})
}

// cleansWebhooksWithTheWorker makes the first message old enough once the server is stopped: only the worker can then
// erase it.
func cleansWebhooksWithTheWorker(ctx context.Context, own project, database *databases.Database) error {
	var kept paidOrder

	err := own.withServer(ctx, webhookSecrets(), func(ctx context.Context, server projectServer) error {
		left, err := server.leavesOldAndRecentWebhooks(ctx, database)
		kept = left

		return err
	})
	if err = errors.Join(err, own.runSQLFile(ctx, database, olderWebhooks)); err != nil {
		return err
	}

	err = own.whileWorkerRuns(ctx, func() error {
		return askWithin(ctx, longestCleaning, func() error { return hasOneWebhook(ctx, database) })
	})

	return errors.Join(err, own.withServer(ctx, webhookSecrets(), kept.isDoneOnce))
}

func hasOneWebhook(ctx context.Context, database *databases.Database) error {
	return rowCount{"received_webhooks", 1, 1}.check(ctx, database)
}

// paidOrder is an order that two messages paid, and the second of them.
type paidOrder struct {
	id     string
	recent webhookMessage
}

// leavesOldAndRecentWebhooks leaves one message of 29 days, and one of this moment. The file then runs once more.
func (s projectServer) leavesOldAndRecentWebhooks(
	ctx context.Context, database *databases.Database,
) (paidOrder, error) {
	server := orderServer{s.client}

	id, err := server.placeConfirmedOrder(ctx)
	if err != nil {
		return paidOrder{}, err
	}

	old, recent := newWebhookMessage(paymentOf(id, 5)), newWebhookMessage(paymentOf(id, 5))

	return paidOrder{id, recent}, errors.Join(
		server.accepts(ctx, cardService().signedByStandard(old)),
		s.runSQLFile(ctx, database, olderWebhooks),
		server.accepts(ctx, cardService().signedByStandard(recent)),
	)
}

func (o paidOrder) isDone(ctx context.Context, server projectServer) error {
	return orderServer{server.client}.hasPaid(ctx, o.id, 10)
}

// isDoneOnce sends the second message again: the core still knows that it is a double.
func (o paidOrder) isDoneOnce(ctx context.Context, server projectServer) error {
	o.recent.sent = time.Now()

	return errors.Join(
		orderServer{server.client}.accepts(ctx, cardService().signedByStandard(o.recent)), o.isDone(ctx, server),
	)
}
