package checks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// quietTime is how long a check waits for a webhook that must not come.
const quietTime = 2 * time.Second

func sentWebhooks() []Check {
	afterwards := Check{Says: "sends a webhook to each subscriber after the action, and nothing when the action refuses",
		Rules: []string{"B17"}, Step: 10}

	return append([]Check{
		{Says: "sends to the other subscribers, once, while one of them fails",
			Rules: []string{"B17"}, Step: 10, Run: onPublisherWitness(map[string]http.HandlerFunc{
				"/down": answersAlways(http.StatusServiceUnavailable),
			}, sendsWhileOneFails)},
		{Says: "tries again a webhook that failed, with the same number, and signs the time of the new try",
			Rules: []string{"B18", "F9"}, Step: 10, Run: onPublisherWitness(map[string]http.HandlerFunc{
				"/busy": failsOnce(http.StatusServiceUnavailable, 4),
			}, triesAgainWithTheSameNumber)},
		{Says: "sends no webhook to a private address, and follows no redirection",
			Rules: []string{"B18", "P16"}, Step: 10, Run: sendsNothingElsewhere},
		{Says: "sends no webhook of more than 64 KB",
			Rules: []string{"B18"}, Step: 10, Run: onPublisherWitness(nil, sendsNoLongWebhook)},
		{Says: "waits 15 seconds for a subscriber that does not answer, and does not delay the others",
			Rules: []string{"B17", "B18"}, Step: 10, Run: givesUpAfter15Seconds},
		{Says: "stops after the answer 410, and tells the project",
			Rules: []string{"B19"}, Step: 10, Run: onPublisherWitness(map[string]http.HandlerFunc{
				"/gone": answersAlways(http.StatusGone),
			}, stopsWhenTheSubscriberIsGone)},
		{Says: "refuses to start without the key that signs the webhooks, or with a short one",
			Rules: []string{"B17", "P2"}, Step: 10, Run: onOrderWitness(refusesWrongSendingKeys)},
		{Says: "refuses to start without the table of the background work, when the project sends webhooks",
			Rules: []string{"B17", "K18"}, Step: 10, Run: onOrderWitness(refusesWithoutMigrationOf(
				"background_jobs", startRefusal{webhookSecrets(), []string{"orbel add jobs"}},
			))},
	}, onEachDatabaseWithPublisher(afterwards, sendsAfterTheAction)...)
}

func onPublisherWitness(
	answers map[string]http.HandlerFunc,
	run func(context.Context, webhookPublisher, *webhookReceiver) error,
) func(context.Context, Witness) error {
	return onOrderWitness(onSQLiteProject(onPublisherWithReceiver(answers, run)))
}

func onEachDatabaseWithPublisher(
	check Check,
	run func(context.Context, webhookPublisher, *webhookReceiver) error,
) []Check {
	return eachOn(onOrderWitness, onEachDatabase(check, onPublisherWithReceiver(nil, run)))
}

// sendsAfterTheAction uses a text that JSON writes with twice as many bytes: a webhook of 64 KB that is kept in JSON is
// longer than a `TEXT` of MySQL.
func sendsAfterTheAction(ctx context.Context, publisher webhookPublisher, receiver *webhookReceiver) error {
	text := strings.Repeat(`"`, 32000)

	err := errors.Join(
		publisher.subscribeAll(ctx, receiver, "/first", "/second"),
		publisher.announceAndRefuse(ctx, "refused"),
		publisher.announce(ctx, text).Is(http.StatusNoContent),
	)
	if err != nil {
		return err
	}

	time.Sleep(quietTime)

	if err := errors.Join(receiver.hasReceived("/first", 0), receiver.hasReceived("/second", 0)); err != nil {
		return fmt.Errorf("the action called the network: %w", err)
	}

	return publisher.whileWorkerRuns(ctx, func() error {
		_, first := receiver.waitFor(ctx, "/first", 1)
		_, second := receiver.waitFor(ctx, "/second", 1)

		time.Sleep(quietTime)

		return errors.Join(
			first, second, receiver.receivedOnly("/first", text), receiver.receivedOnly("/second", text),
		)
	})
}

// receivedOnly says whether a path received one webhook, with this text, in the common format.
func (r *webhookReceiver) receivedOnly(path, text string) error {
	if err := r.hasReceived(path, 1); err != nil {
		return err
	}

	var message struct {
		Type      string            `json:"type"`
		Timestamp time.Time         `json:"timestamp"`
		Data      map[string]string `json:"data"`
	}

	received := r.receivedOn(path)[0]
	if err := json.Unmarshal([]byte(received.body), &message); err != nil {
		return err
	}

	if message.Type != "announcement.published" || message.Data["text"] != text || received.id == "" {
		return fmt.Errorf("%s received another message: number %q, %.300s", path, received.id, received.body)
	}

	if late := received.at.Sub(message.Timestamp); late < -time.Second || late > time.Minute {
		return fmt.Errorf("the message says that it was written %s before it arrived", late)
	}

	return nil
}

func sendsWhileOneFails(ctx context.Context, publisher webhookPublisher, receiver *webhookReceiver) error {
	err := errors.Join(
		publisher.subscribeAll(ctx, receiver, "/down", "/up"),
		publisher.announce(ctx, "Hello").Is(http.StatusNoContent),
	)
	if err != nil {
		return err
	}

	return publisher.whileWorkerRuns(ctx, func() error {
		_, down := receiver.waitFor(ctx, "/down", 2)

		time.Sleep(quietTime)

		once := errors.Join(down, receiver.receivedOnly("/up", "Hello"))
		again := publisher.announce(ctx, "Goodbye").Is(http.StatusNoContent)

		received, err := receiver.waitFor(ctx, "/up", 2)
		if err == nil && received[0].id == received[1].id {
			err = fmt.Errorf("two webhooks have the same number: %s", received[0].id)
		}

		return errors.Join(once, again, err)
	})
}

func sendsNothingElsewhere(ctx context.Context, witness Witness) error {
	undeclared := startPrivateService()
	defer undeclared.server.Close()

	target := startWebhookReceiver(nil)
	defer target.server.Close()

	receiver := startWebhookReceiver(map[string]http.HandlerFunc{
		"/moved": http.RedirectHandler(target.server.URL+"/new", http.StatusTemporaryRedirect).ServeHTTP,
	})
	defer receiver.server.Close()

	return onOrderWitness(onSQLiteProject(onPublisher(func(ctx context.Context, publisher webhookPublisher) error {
		_, plain := publisher.subscribe(ctx, undeclared.server.URL+"/private")
		_, secure := publisher.subscribe(ctx, strings.Replace(undeclared.server.URL, "http", "https", 1)+"/private")

		err := errors.Join(
			plain, secure,
			publisher.subscribeAll(ctx, receiver, "/moved", "/good"),
			publisher.announce(ctx, "Hello").Is(http.StatusNoContent),
		)
		if err != nil {
			return err
		}

		return publisher.whileWorkerRuns(ctx, func() error {
			_, good := receiver.waitFor(ctx, "/good", 1)
			_, moved := receiver.waitFor(ctx, "/moved", 1)

			time.Sleep(quietTime)

			return errors.Join(good, moved, target.hasReceived("/new", 0), undeclared.receivedNothing())
		})
	}, receiver.host(), target.host())))(ctx, witness)
}

// sendsNoLongWebhook gives two texts just above 64 KB: the letters of the second one have two bytes. The rule does not
// say when the core refuses them.
func sendsNoLongWebhook(ctx context.Context, publisher webhookPublisher, receiver *webhookReceiver) error {
	err := errors.Join(
		publisher.subscribeAll(ctx, receiver, "/good"),
		publisher.announce(ctx, strings.Repeat("a", 65536)).Failure(),
		publisher.announce(ctx, strings.Repeat("é", 32768)).Failure(),
		publisher.announce(ctx, "Hello").Is(http.StatusNoContent),
	)
	if err != nil {
		return err
	}

	return publisher.whileWorkerRuns(ctx, func() error {
		_, received := receiver.waitFor(ctx, "/good", 1)

		time.Sleep(quietTime)

		return errors.Join(received, receiver.receivedOnly("/good", "Hello"))
	})
}

func refusesWrongSendingKeys(ctx context.Context, witness Witness) error {
	long := webhookSecrets()["WEBHOOK_SENDING_KEY"]

	return checkEach(map[string]string{
		"no key": "", "a short key": long[:31], "a short old key": long + "," + long[:31],
	}, func(key string) error {
		settings := webhookSecrets()
		settings["WEBHOOK_SENDING_KEY"] = key

		return startRefusal{settings, []string{"WEBHOOK_SENDING_KEY"}}.check(ctx, witness)
	})
}
