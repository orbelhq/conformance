package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/orbelhq/conformance/api"
)

// defaultMethod is the one of the witness when the service gives none.
const defaultMethod = "card"

// payment is what an order must keep of a webhook.
type payment struct {
	method, tip string
}

// webhookPayments checks how the core reads what a webhook tells.
func webhookPayments() []Check {
	return []Check{
		{Says: "reads the data of a webhook as it reads the answer of a service",
			Rules: []string{"B16", "B43"}, Step: 10, Run: onOrderServer(readsPaymentsOfServices)},
		{Says: "refuses a webhook whose data are wrong, and accepts the same number once they are corrected",
			Rules: []string{"B15", "B43"}, Step: 10, Run: onOrderServer(refusesWrongPayments)},
		{Says: "refuses to start when an address of webhooks declares no type, the same one twice, or holds a value",
			Rules: []string{"B16"}, Step: 10, Run: refusesWrongWebhookRoutes},
	}
}

func paymentWith(data string) webhookMessage {
	return newWebhookMessage(`{"type":"payment.succeeded","data":{` + data + `}}`)
}

// readsPaymentsOfServices sends 17 digits: a core that reads them as a `float` loses the last one.
func readsPaymentsOfServices(ctx context.Context, server orderServer) error {
	const digits = "12345678901.123456"

	return checkEach(map[string]struct {
		more     string
		expected payment
	}{
		"no optional field":           {`"amount":1`, payment{defaultMethod, "0"}},
		"null in each optional field": {`"amount":1,"method":null,"tip":null`, payment{defaultMethod, "0"}},
		"a decimal without quotes":    {`"amount":1,"method":"transfer","tip":12.5`, payment{"transfer", "12.5"}},
		"a decimal in a text":         {`"amount":1,"tip":"12.5"`, payment{defaultMethod, "12.5"}},
		"a decimal with a last zero":  {`"amount":1,"tip":0.10`, payment{defaultMethod, "0.1"}},
		"many digits":                 {`"amount":1,"tip":` + digits, payment{defaultMethod, digits}},
	}, func(sent struct {
		more     string
		expected payment
	},
	) error {
		return errors.Join(
			server.keepsPayment(ctx, `"order_id":%s,`+sent.more, sent.expected),
			server.keepsPayment(ctx, `"orderId":%s,`+sent.more, sent.expected),
		)
	})
}

// keepsPayment gives the identifier of a new order the place of `%s`. A class of the project reads what the bank sends.
func (s orderServer) keepsPayment(ctx context.Context, data string, expected payment) error {
	for name, send := range map[string]func(webhookMessage) api.Request{
		"Standard Webhooks": cardService().signedByStandard,
		"the bank":          signedByTheBankWithItsNumber,
	} {
		order, err := s.placeConfirmedOrder(ctx)
		if err == nil {
			err = s.accepts(ctx, send(paymentWith(fmt.Sprintf(data, quoted(order)))))
		}

		if err = errors.Join(err, s.hasPayment(ctx, order, expected)); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}

	return nil
}

// signedByTheBankWithItsNumber writes the number of the message in its body.
func signedByTheBankWithItsNumber(message webhookMessage) api.Request {
	message.body = `{"id":` + quoted(message.id) + `,` + message.body[1:]

	return bankService().signedLikeTheBank(message)
}

func (s orderServer) hasPayment(ctx context.Context, order string, expected payment) error {
	var found orderView

	answer := s.client.Get(ctx, orders+"/"+order)

	err := answer.Read(http.StatusOK, &found)
	if err == nil && (found.Paid != 1 || payment{found.Method, found.Tip} != expected) {
		err = answer.Wrong("expected 1 paid, and %+v", expected)
	}

	return err
}

func refusesWrongPayments(ctx context.Context, server orderServer) error {
	return checkEach(map[string]string{
		"no order":                `"amount":1`,
		"null for the order":      `"orderId":null,"amount":1`,
		"a number for the order":  `"orderId":7,"amount":1`,
		"no amount":               `"orderId":%s`,
		"null for the amount":     `"orderId":%s,"amount":null`,
		"a text for the amount":   `"orderId":%s,"amount":"much"`,
		"a decimal for a whole":   `"orderId":%s,"amount":1.5`,
		"a number for a text":     `"orderId":%s,"amount":1,"method":7`,
		"a decimal for a text":    `"orderId":%s,"amount":1,"method":7.5`,
		"an exponent":             `"orderId":%s,"amount":1,"tip":1e3`,
		"a boolean for a decimal": `"orderId":%s,"amount":1,"tip":true`,
	}, func(data string) error {
		order, err := server.placeConfirmedOrder(ctx)
		if err != nil {
			return err
		}

		wrong := paymentWith(strings.ReplaceAll(data, "%s", quoted(order)))
		corrected := wrong
		corrected.body = paymentOf(order, 1)

		return errors.Join(
			server.client.Send(ctx, cardService().signedByStandard(wrong)).
				RefusesWith(http.StatusUnprocessableEntity, "invalid_input"),
			server.hasPaid(ctx, order, 0),
			server.accepts(ctx, cardService().signedByStandard(corrected)), server.hasPaid(ctx, order, 1),
		)
	})
}

// refusesWrongWebhookRoutes starts projects of the folder `webhooks/faults`. The refusal names the address.
func refusesWrongWebhookRoutes(ctx context.Context, witness Witness) error {
	return checkEach(map[string]string{
		"no type": "no-type", "twice the same type": "type-written-twice", "a value in the address": "value-in-address",
	}, func(name string) error {
		return onOrderWitness(refusesFaultyWitness(name, startRefusal{webhookSecrets(), []string{"/v1/webhooks/cards"}}))(
			ctx, witness)
	})
}
