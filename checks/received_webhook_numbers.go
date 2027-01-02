package checks

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/orbelhq/conformance/api"
)

// receivesOnce signs the same message again later, as a service does when it did not see the answer.
func receivesOnce(ctx context.Context, server orderServer) error {
	order, err := server.placeConfirmedOrder(ctx)
	if err != nil {
		return err
	}

	first := newWebhookMessage(paymentOf(order, 1))
	again := first
	again.sent = again.sent.Add(time.Second)
	atSameTime := cardService().signedByStandard(newWebhookMessage(paymentOf(order, 2)))

	_, err = countOf(
		atOnce(6, func() api.Answer { return server.client.Send(ctx, atSameTime) }), http.StatusNoContent,
	)

	return errors.Join(
		err,
		server.accepts(ctx, cardService().signedByStandard(first)),
		server.accepts(ctx, cardService().signedByStandard(again)),
		server.hasPaid(ctx, order, 3),
	)
}

func acceptsTheSameNumberFromTwoServices(ctx context.Context, server orderServer) error {
	order, err := server.placeConfirmedOrder(ctx)
	if err != nil {
		return err
	}

	fromCards := newWebhookMessage(paymentOf(order, 1))
	fromWallets := fromCards
	fromWallets.body = paymentOf(order, 2)

	return errors.Join(
		server.accepts(ctx, cardService().signedByStandard(fromCards)),
		server.accepts(ctx, walletService().signedByStandard(fromWallets)),
		server.hasPaid(ctx, order, 3),
	)
}

func forgetsARefusedWebhook(ctx context.Context, server orderServer) error {
	order, err := server.placeOrder(ctx)
	if err != nil {
		return err
	}

	payment := cardService().signedByStandard(newWebhookMessage(paymentOf(order, 1)))

	return errors.Join(
		server.client.Send(ctx, payment).RefusesWith(http.StatusConflict, "order_not_confirmed"),
		server.confirm(ctx, order),
		server.accepts(ctx, payment),
		server.accepts(ctx, payment),
		server.hasPaid(ctx, order, 1),
	)
}

func ignoresWhatItDoesNotKnow(ctx context.Context, server orderServer) error {
	order, err := server.placeConfirmedOrder(ctx)
	if err != nil {
		return err
	}

	undeclared := `{"type":"payment.lost","data":{"reason":"unknown"}}`
	withMore := `{"type":"payment.succeeded","apiVersion":"2027-01","data":{"orderId":` + quoted(order) +
		`,"amount":1,"card":{"country":"FR"}}}`

	return errors.Join(
		server.accepts(ctx, cardService().signedByStandard(newWebhookMessage(undeclared))),
		server.accepts(ctx, cardService().signedByStandard(newWebhookMessage(withMore))),
		server.hasPaid(ctx, order, 1),
	)
}

func refusesWrongSecrets(ctx context.Context, witness Witness) error {
	return checkEach(map[string]string{
		"no secret": "", "the secret of another setting": misplacedValue, "not in base64": "whsec_***",
	}, func(secret string) error {
		settings := webhookSecrets()
		settings["WALLET_WEBHOOK_SECRET"] = secret

		return startRefusal{settings, []string{"WALLET_WEBHOOK_SECRET"}}.check(ctx, witness)
	})
}
