package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/program"
)

const (
	// failoverCountry, weightedCountry, stickyCountry and tokenCountry begin the phone numbers of a line of the witness.
	// anyCountry is for its last line, where each company has its turn.
	failoverCountry = "+225"
	weightedCountry = "+226"
	stickyCountry   = "+227"
	tokenCountry    = "+229"
	anyCountry      = "+228"

	shippedNotification = "OrderShippedNotification"
	paidNotification    = "OrderPaidNotification"
)

func notifications() []Check {
	return []Check{
		{Says: "sends each channel of a notification in a job of its own",
			Rules: []string{"B28", "B11", "F24"}, Step: 10, Run: onNotifier(sendsEachChannelApart)},
		{Says: "reads a message again at each try",
			Rules: []string{"B29", "B30"}, Step: 10, Run: onNotifier(readsAMessageAgain)},
		{Says: "keeps no phone number and no text in the jobs and in the logs",
			Rules: []string{"B29"}, Step: 10,
			Run: onWitnessIn("notifications", onPostgreSQLProject(hidesTheMessages))},
		{Says: "writes in the logs each message that leaves",
			Rules: []string{"O12"}, Step: 10, Run: onNotifier(writesTheSentMessages)},
		{Says: "skips a message without a number",
			Rules: []string{"B30"}, Step: 10, Run: onNotifier(skipsAMessageToNobody)},
		{Says: "gives up a message that comes too late, and does not set it aside",
			Rules: []string{"B34"}, Step: 10, Run: onNotifier(givesUpLateMessages)},
	}
}

// sendsEachChannelApart ships an order twice, and starts the worker later: the server itself sends nothing. The first
// WhatsApp message then fails for ten seconds, and holds only the second one.
func sendsEachChannelApart(ctx context.Context, server notifier) error {
	server.whatsapp.willAnswerStatuses(http.StatusServiceUnavailable, http.StatusOK).willAskToWait("10")

	phone := phoneNumber(anyCountry, 1)

	order, err := server.placeOrder(ctx, phone)
	err = errors.Join(
		err, server.ship(ctx, order), server.ship(ctx, order), sleep(ctx, quietTime),
		server.wentTo(phone, ""), server.whatsapp.receivedExactly(0),
	)
	if err != nil {
		return err
	}

	return server.whileWorkerRuns(ctx, func() error {
		_, err := server.waitForSMS(ctx, 2, phone)
		err = errors.Join(
			err, server.waitUntilCounted(ctx, order, 2), server.whatsapp.waitForCalls(ctx, 1), sleep(ctx, quietTime),
			server.whatsapp.receivedExactly(1), server.whatsapp.waitForCalls(ctx, 3), sleep(ctx, quietTime),
			server.whatsapp.receivedExactly(3), server.waitUntilCounted(ctx, order, 2),
		)

		sent, readErr := server.smsTo(phone)
		if err = errors.Join(err, readErr); err == nil && len(sent) != 2 {
			err = fmt.Errorf("the companies received %d SMS, expected 2", len(sent))
		}

		return err
	})
}

// readsAMessageAgain changes the phone number between two tries, then takes it away.
func readsAMessageAgain(ctx context.Context, server notifier) error {
	server.whatsapp.willAnswerStatuses(http.StatusServiceUnavailable).willAskToWait("4")

	first, second := phoneNumber(anyCountry, 1), phoneNumber(anyCountry, 2)

	order, err := server.placeOrder(ctx, first)
	if err = errors.Join(err, server.ship(ctx, order)); err != nil {
		return err
	}

	return server.whileWorkerRuns(ctx, func() error {
		err := errors.Join(
			server.whatsapp.waitForCalls(ctx, 1), server.changePhone(ctx, order, second),
			server.whatsapp.waitForCalls(ctx, 2), server.changePhone(ctx, order, ""),
			askUntilRight(ctx, func() error { return server.showsNoJobOf(ctx, shippedNotification) }),
			server.whatsapp.receivedExactly(2),
		)

		sent, readErr := messagesOf(0, server.whatsapp)
		if err = errors.Join(err, readErr); err != nil {
			return err
		}

		if sent[0].To != first || sent[1].To != second {
			return fmt.Errorf("the tries wrote to %s, then %s; expected %s, then %s", sent[0].To, sent[1].To, first, second)
		}

		return nil
	})
}

// hidesTheMessages makes each company repeat the message in its refusal, as some do.
func hidesTheMessages(ctx context.Context, own project, database *databases.Database) error {
	return startNotifier(nil, func(ctx context.Context, server notifier) error {
		phone := phoneNumber(anyCountry, 1)
		for _, company := range append(server.companies, server.whatsapp) {
			company.willAnswerStatuses(http.StatusInternalServerError).
				willAnswerBody("{" + field("error", phone+" refused: Your order left.") + "}")
		}

		order, err := server.placeOrder(ctx, phone)
		if err = errors.Join(err, server.ship(ctx, order)); err != nil {
			return err
		}

		return server.whileRuns(ctx, program.Work, func(worker *program.Server) error {
			_, err := server.waitForSMS(ctx, 2, phone)
			jobs, readErr := database.Run(ctx, "SELECT CAST(background_jobs AS text) FROM background_jobs")

			if err = errors.Join(err, readErr); err != nil {
				return err
			}

			if !strings.Contains(jobs, order) {
				return fmt.Errorf("the table of the jobs does not hold the event of the order: %.800s", jobs)
			}

			return errors.Join(
				holdsNoMessage("the table of the jobs", jobs, phone),
				holdsNoMessage("the logs", worker.Output.Text(), phone),
			)
		})
	})(ctx, own)
}

func holdsNoMessage(place, text, phone string) error {
	for _, part := range []string{strings.TrimPrefix(phone, "+"), "Your order"} {
		if strings.Contains(text, part) {
			return fmt.Errorf("%s holds %q: %.800s", place, part, text)
		}
	}

	return nil
}

func writesTheSentMessages(ctx context.Context, server notifier) error {
	return server.whileRuns(ctx, program.Work, func(worker *program.Server) error {
		return errors.Join(
			server.shipTo(ctx, phoneNumber(failoverCountry, 1)),
			waitForLines(ctx, worker, eventLines{"notification.sent", "info", 2}),
		)
	})
}

func skipsAMessageToNobody(ctx context.Context, server notifier) error {
	return server.whileRuns(ctx, program.Work, func(worker *program.Server) error {
		order, err := server.placeOrder(ctx, "")
		err = errors.Join(
			err, server.ship(ctx, order), server.waitUntilCounted(ctx, order, 1), sleep(ctx, quietTime),
			server.showsNoJobOf(ctx, shippedNotification),
			waitForLines(ctx, worker, eventLines{"notification.skipped", "info", 2}),
		)

		for _, company := range append(server.companies, server.whatsapp) {
			err = errors.Join(err, company.receivedExactly(0))
		}

		return err
	})
}

// givesUpLateMessages waits longer than the 3 seconds that the witness gives to this notification: before the first
// try, then between two tries.
func givesUpLateMessages(ctx context.Context, server notifier) error {
	const tooLate = 5 * time.Second

	waiting, failing := phoneNumber(failoverCountry, 1), phoneNumber(failoverCountry, 2)

	first, err := server.placeOrder(ctx, waiting)
	if err = errors.Join(err, server.pay(ctx, first), sleep(ctx, tooLate)); err != nil {
		return err
	}

	server.companies[0].willAnswerStatuses(http.StatusInternalServerError, http.StatusOK).willAskToWait("5")

	return server.whileRuns(ctx, program.Work, func(worker *program.Server) error {
		second, err := server.placeOrder(ctx, failing)
		err = errors.Join(err, server.waitForTheWorker(ctx), server.pay(ctx, second))
		_, sendErr := server.waitForSMS(ctx, 1, failing)

		err = errors.Join(
			err, sendErr, sleep(ctx, timeForNewTries), server.showsNoJobOf(ctx, paidNotification),
			server.succeeds(ctx, program.RetryJobs), sleep(ctx, quietTime),
			waitForLines(ctx, worker, eventLines{"notification.expired", "info", 2}),
		)

		sent, readErr := server.smsTo(waiting, failing)
		if err = errors.Join(err, readErr); err == nil && len(sent) != 1 {
			err = fmt.Errorf("the companies received %d SMS, expected only the first try of the second one", len(sent))
		}

		return err
	})
}

// waitForTheWorker ships an order that has no phone number, and waits until the worker did its other job.
func (n notifier) waitForTheWorker(ctx context.Context) error {
	order, err := n.placeOrder(ctx, "")

	return errors.Join(err, n.ship(ctx, order), n.waitUntilCounted(ctx, order, 1))
}
