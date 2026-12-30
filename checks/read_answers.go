package checks

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/orbelhq/conformance/api"
)

// defaultCurrency is the one of the witness when the service gives none.
const defaultCurrency = "EUR"

// deliveryView is what the witness read in the answer of a service.
type deliveryView struct {
	TrackingNumber string  `json:"trackingNumber"`
	Grams          int     `json:"grams"`
	Note           rawJSON `json:"note"`
	Price          rawJSON `json:"price"`
	Currency       string  `json:"currency"`
	LabelCount     int     `json:"labelCount"`
}

// rawJSON keeps a value as it is written: it tells `null` from a text without any letter, and from no field at all.
type rawJSON string

func (r *rawJSON) UnmarshalJSON(written []byte) error {
	*r = rawJSON(written)

	return nil
}

const absent rawJSON = "null"

// deliveryAnswer is an answer of the service, and what the witness must read in it.
type deliveryAnswer struct {
	body     string
	expected deliveryView
}

func (s callingServer) readDelivery(ctx context.Context, body string) api.Answer {
	return s.client.Get(ctx, "/v1/deliveries?url="+s.services[0].willAnswerBody(body).URL)
}

func readsAnswersByField(ctx context.Context, server callingServer) error {
	complete := deliveryView{TrackingNumber: "A1", Grams: 5, Note: `"left"`, Price: absent, Currency: defaultCurrency}
	least := deliveryView{TrackingNumber: "A1", Grams: 5, Note: absent, Price: absent, Currency: defaultCurrency}

	return errors.Join(
		server.readsEachDelivery(ctx, map[string]deliveryAnswer{
			"the names of the service": {`{"tracking_number":"A1","grams":5,"note":"left"}`, complete},
			"the names of the project": {`{"trackingNumber":"A1","grams":5,"note":"left"}`, complete},
			"a field that is unknown":  {`{"trackingNumber":"A1","grams":5,"note":"left","color":{"a":[1]}}`, complete},
			"no optional field":        {`{"trackingNumber":"A1","grams":5}`, least},
			"null in each optional field": {
				`{"trackingNumber":"A1","grams":5,"note":null,"price":null,"currency":null,"labels":null}`, least,
			},
		}),
		server.refusesEachDelivery(ctx, map[string]string{
			"a field that is missing":  `{"trackingNumber":"A1"}`,
			"a text for a number":      `{"trackingNumber":"A1","grams":"heavy"}`,
			"a number for a text":      `{"trackingNumber":7,"grams":5}`,
			"a decimal for a text":     `{"trackingNumber":7.5,"grams":5}`,
			"a decimal for a whole":    `{"trackingNumber":"A1","grams":5.5}`,
			"nothing for a number":     `{"trackingNumber":"A1","grams":null}`,
			"nothing for a text":       `{"trackingNumber":null,"grams":5}`,
			"a list for an object":     `[]`,
			"a text that is not JSON":  `<html>`,
			"an answer without a body": "",
		}),
	)
}

// readsDecimalsOfAService sends 17 digits: a core that reads them as a `float` loses the last one.
func readsDecimalsOfAService(ctx context.Context, server callingServer) error {
	const digits = "12345678901.123456"

	read, refused := map[string]deliveryAnswer{}, map[string]string{}
	for written, price := range map[string]string{
		`12.5`: "12.5", `"12.5"`: "12.5", `-3`: "-3", `0.10`: "0.1", digits: digits, `"` + digits + `"`: digits,
	} {
		read[written] = deliveryAnswer{deliveryWith(quoted("price") + ":" + written), deliveryView{
			TrackingNumber: "A1", Grams: 5, Note: absent, Price: rawJSON(quoted(price)), Currency: defaultCurrency,
		}}
	}

	for _, written := range []string{`1e3`, `1E3`, `1.5e-2`, `"1e3"`, `true`} {
		refused[written] = deliveryWith(quoted("price") + ":" + written)
	}

	return errors.Join(server.readsEachDelivery(ctx, read), server.refusesEachDelivery(ctx, refused))
}

// readsLongListsOfAService sends a list that is longer than any list that a client of the API can send.
func readsLongListsOfAService(ctx context.Context, server callingServer) error {
	const count = 20_000

	labels := `"labels":[{"text":"a"}` + strings.Repeat(`,{"text":"a"}`, count-1) + `]`

	return server.readsEachDelivery(ctx, map[string]deliveryAnswer{"a long list": {
		deliveryWith(labels), deliveryView{
			TrackingNumber: "A1", Grams: 5, Note: absent, Price: absent, Currency: defaultCurrency, LabelCount: count,
		},
	}})
}

func deliveryWith(fields string) string {
	return `{"trackingNumber":"A1","grams":5,` + fields + `}`
}

func (s callingServer) readsEachDelivery(ctx context.Context, answers map[string]deliveryAnswer) error {
	return checkEach(answers, func(one deliveryAnswer) error {
		var delivery deliveryView

		answer := s.readDelivery(ctx, one.body)

		err := answer.Read(http.StatusOK, &delivery)
		if err == nil && delivery != one.expected {
			err = answer.Wrong("the witness read %+v, expected %+v", delivery, one.expected)
		}

		return err
	})
}

func (s callingServer) refusesEachDelivery(ctx context.Context, bodies map[string]string) error {
	return checkEach(bodies, func(body string) error { return isInternalError(s.readDelivery(ctx, body)) })
}
