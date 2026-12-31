package checks

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

func receivedWebhooks() []Check {
	once := Check{Says: "does once a webhook that comes again, or six times at once", Rules: []string{"B15"}, Step: 10}

	return append([]Check{
		{Says: "receives a webhook that its service signed, without a session",
			Rules: []string{"B14"}, Step: 10, Run: onOrderServer(receivesASignedWebhook)},
		{Says: "refuses a webhook without the right signature, and does not say why",
			Rules: []string{"B14", "H25"}, Step: 10, Run: onOrderServer(refusesWrongSignatures)},
		{Says: "refuses a webhook that was signed more than 5 minutes ago, or ahead",
			Rules: []string{"B14"}, Step: 10, Run: onOrderServer(refusesOldWebhooks)},
		{Says: "accepts the new secret of a service and the old one, while it changes",
			Rules: []string{"B14"}, Step: 10, Run: acceptsBothSecrets},
		{Says: "receives a webhook that its service signs in its own way",
			Rules: []string{"B14", "B15"}, Step: 10, Run: onOrderServer(receivesAWebhookOfTheBank)},
		{Says: "does both webhooks when two services send the same number",
			Rules: []string{"B15"}, Step: 10, Run: onOrderServer(acceptsTheSameNumberFromTwoServices)},
		{Says: "does a webhook that comes again after the action refused it",
			Rules: []string{"B15"}, Step: 10, Run: onOrderServer(forgetsARefusedWebhook)},
		{Says: "ignores the types of webhook that the project does not declare, and the fields that it does not know",
			Rules: []string{"B16"}, Step: 10, Run: onOrderServer(ignoresWhatItDoesNotKnow)},
		{Says: "refuses to start without the secret of a service, or with a wrong one",
			Rules: []string{"B14", "P2"}, Step: 10, Run: onOrderWitness(refusesWrongSecrets)},
		{Says: "refuses to start without the table of the webhooks, and gives the command that writes it",
			Rules: []string{"B15", "K18"}, Step: 10, Run: onOrderWitness(refusesWithoutMigrationOf(
				"received_webhooks", startRefusal{webhookSecrets(), []string{"orbel add webhooks"}},
			))},
	}, onEachDatabaseWithOrders(once, receivesOnce)...)
}

func onOrderWitness(run func(context.Context, Witness) error) func(context.Context, Witness) error {
	return onWitnessIn("webhooks", run)
}

func onOrderProject(
	settings program.Settings,
	run func(context.Context, orderServer) error,
) func(context.Context, project) error {
	return func(ctx context.Context, own project) error {
		maps.Copy(own.settings, webhookSecrets())
		maps.Copy(own.settings, settings)

		return onProjectServer(func(ctx context.Context, client api.Client) error {
			return run(ctx, orderServer{client})
		})(ctx, own)
	}
}

func onOrderServer(run func(context.Context, orderServer) error) func(context.Context, Witness) error {
	return onOrderWitness(onSQLiteProject(onOrderProject(nil, run)))
}

func onEachDatabaseWithOrders(check Check, run func(context.Context, orderServer) error) []Check {
	return eachOn(onOrderWitness, onEachDatabase(check, onOrderProject(nil, run)))
}

// receivesASignedWebhook sends unusual spaces, because the signature is made from the bytes, not from the values.
func receivesASignedWebhook(ctx context.Context, server orderServer) error {
	order, err := server.placeConfirmedOrder(ctx)
	if err != nil {
		return err
	}

	spaced := newWebhookMessage("{ \"type\" : \"payment.succeeded\",\n \"data\" : { \"amount\" : 2, \"orderId\" : " +
		quoted(order) + " } }")
	severalSignatures := cardService().signedByStandard(newWebhookMessage(paymentOf(order, 4)))
	severalSignatures.Headers["Webhook-Signature"] = "v1,AAAA v2,BBBB " + severalSignatures.Headers["Webhook-Signature"]

	return errors.Join(
		server.accepts(ctx, cardService().signedByStandard(newWebhookMessage(paymentOf(order, 1)))),
		server.accepts(ctx, cardService().signedByStandard(spaced)),
		server.accepts(ctx, severalSignatures),
		server.hasPaid(ctx, order, 7),
	)
}

func refusesWrongSignatures(ctx context.Context, server orderServer) error {
	order, err := server.placeConfirmedOrder(ctx)
	if err != nil {
		return err
	}

	message := newWebhookMessage(paymentOf(order, 1))
	changed := func(change func(*api.Request)) api.Request {
		request := cardService().signedByStandard(message)
		change(&request)

		return request
	}
	header := func(name, value string) api.Request {
		return changed(func(request *api.Request) { request.Headers[name] = value })
	}
	_, version1, _ := strings.Cut(cardService().signedByStandard(message).Headers["Webhook-Signature"], ",")
	later := webhookMessageSentAt(time.Now().Add(time.Minute), "")
	undeclared := `{"type":"payment.lost","data":{}}`
	wrong := map[string]api.Request{
		"no header":                    {Method: http.MethodPost, Path: cardWebhooks, Body: message.body},
		"no signature":                 header("Webhook-Signature", ""),
		"a false signature":            header("Webhook-Signature", "v1,AAAA"),
		"another version":              header("Webhook-Signature", "v2,"+version1),
		"another number":               header("Webhook-Id", "msg_other"),
		"no number":                    cardService().signedByStandard(webhookMessage{"", time.Now(), message.body}),
		"another time":                 header("Webhook-Timestamp", later.timestamp()),
		"no time":                      header("Webhook-Timestamp", ""),
		"another amount":               changed(func(request *api.Request) { request.Body = paymentOf(order, 9) }),
		"the wrong service":            changed(func(request *api.Request) { request.Path = walletWebhooks }),
		"an undeclared type, unsigned": {Method: http.MethodPost, Path: cardWebhooks, Body: undeclared},
	}

	return errors.Join(refusesWithoutSayingWhy(ctx, server.client, wrong), server.hasPaid(ctx, order, 0))
}

// refusesWithoutSayingWhy expects the same sentence each time: another one would say why.
func refusesWithoutSayingWhy(ctx context.Context, client api.Client, wrong map[string]api.Request) error {
	details := map[string]bool{}

	err := checkEach(wrong, func(request api.Request) error {
		answer := client.Send(ctx, request)

		problem, err := answer.Problem(http.StatusUnauthorized)
		details[problem.Detail+answer.Headers.Get("WWW-Authenticate")] = true

		if err != nil {
			return err
		}

		return answer.RefusesWith(http.StatusUnauthorized, "unauthenticated")
	})
	if err == nil && len(details) != 1 {
		err = fmt.Errorf("the refusals say why: %q", slices.Sorted(maps.Keys(details)))
	}

	return err
}

func refusesOldWebhooks(ctx context.Context, server orderServer) error {
	order, err := server.placeConfirmedOrder(ctx)
	if err != nil {
		return err
	}

	signedIn := func(delay time.Duration, amount int) api.Request {
		return cardService().signedByStandard(webhookMessageSentAt(time.Now().Add(delay), paymentOf(order, amount)))
	}

	const limit, margin = 5 * time.Minute, 15 * time.Second

	falseSignature := signedIn(0, 100)
	falseSignature.Headers["Webhook-Signature"] = "v1,AAAA"

	return errors.Join(
		refusesWithoutSayingWhy(ctx, server.client, map[string]api.Request{
			"too old":                         signedIn(-limit-margin, 100),
			"too early":                       signedIn(limit+margin, 100),
			"on time, with a false signature": falseSignature,
		}),
		server.accepts(ctx, signedIn(-limit+margin, 1)),
		server.accepts(ctx, signedIn(limit-margin, 2)),
		server.hasPaid(ctx, order, 3),
	)
}

func acceptsBothSecrets(ctx context.Context, witness Witness) error {
	cards, cardsAfter, other := cardService(), cardService(), cardService()
	bank, bankAfter := bankService(), bankService()
	cardsAfter.secret, bankAfter.secret = "the-next-secret-of-the-cards-32b", "the-next-secret-of-the-bank-32-b"
	other.secret = "a-secret-that-nobody-has-32-byte"
	settings := program.Settings{
		"CARD_WEBHOOK_SECRET": cardsAfter.standardSecret() + "," + cards.standardSecret(),
		"BANK_WEBHOOK_SECRET": bankAfter.secret + "," + bank.secret,
	}

	return onOrderWitness(onSQLiteProject(onOrderProject(settings, func(ctx context.Context, server orderServer) error {
		order, err := server.placeConfirmedOrder(ctx)
		if err != nil {
			return err
		}

		return errors.Join(
			server.accepts(ctx, cards.signedByStandard(newWebhookMessage(paymentOf(order, 1)))),
			server.accepts(ctx, cardsAfter.signedByStandard(newWebhookMessage(paymentOf(order, 2)))),
			refusesWithoutSayingWhy(ctx, server.client, map[string]api.Request{
				"another secret": other.signedByStandard(newWebhookMessage(paymentOf(order, 100))),
			}),
			server.accepts(ctx, bank.signedLikeTheBank(newWebhookMessage(paymentOfTheBank("transfer_1", order, 4)))),
			server.accepts(ctx, bankAfter.signedLikeTheBank(newWebhookMessage(paymentOfTheBank("transfer_2", order, 8)))),
			server.hasPaid(ctx, order, 15),
		)
	})))(ctx, witness)
}

func receivesAWebhookOfTheBank(ctx context.Context, server orderServer) error {
	order, err := server.placeConfirmedOrder(ctx)
	if err != nil {
		return err
	}

	message := newWebhookMessage(paymentOfTheBank("transfer_1", order, 1))
	old := message
	old.sent = old.sent.Add(-10 * time.Minute)
	other := webhookSender{bankWebhooks, cardService().secret}

	return errors.Join(
		refusesWithoutSayingWhy(ctx, server.client, map[string]api.Request{
			"another secret": other.signedLikeTheBank(message),
			"too old":        bankService().signedLikeTheBank(old),
			"the usual form": bankService().signedByStandard(message),
		}),
		server.accepts(ctx, bankService().signedLikeTheBank(message)),
		server.accepts(ctx, bankService().signedLikeTheBank(message)),
		server.hasPaid(ctx, order, 1),
	)
}
