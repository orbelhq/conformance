package checks

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/orbelhq/conformance/api"
)

// mostValues is for a route that accepts 1 MB or less. Another one accepts as many for each MB. An object and a list
// are values too, like the ones that they hold: https://www.rfc-editor.org/rfc/rfc8259#section-3.
const mostValues = 50_000

// jsonSizes counts the values of a JSON: many small ones take far more memory than their text.
func jsonSizes() []Check {
	return []Check{
		{Says: "accepts 50,000 values in a JSON, and refuses more",
			Rules: []string{"M3", "H25"}, Step: 6, Run: limitsTheValues},
		{Says: "counts an object and a list with what they hold, and as two values when they are empty",
			Rules: []string{"M3"}, Step: 6, Run: countsObjectsAndLists},
		{Says: "accepts 50,000 values for each MB that a route accepts",
			Rules: []string{"M3", "P22"}, Step: 6, Run: acceptsMoreValuesInALargerBody},
		{Says: "answers 413 to too many values, even when their JSON is wrong or too deep",
			Rules: []string{"M3"}, Step: 6, Run: countsBeforeItReads},
		{Says: "does not count the signs of JSON inside a text",
			Rules: []string{"M3"}, Step: 6, Run: countsNoSignInsideAText},
		{Says: "counts the values that follow a text whose last sign is a backslash",
			Rules: []string{"M3"}, Step: 6, Run: countsAfterABackslash},
		{Says: "limits the values of a received webhook",
			Rules: []string{"M3", "B16"}, Step: 10, Run: onOrderServer(limitsTheValuesOfAWebhook)},
	}
}

func jsonList(value string, count int) string {
	return "[" + strings.TrimSuffix(strings.Repeat(value+",", count), ",") + "]"
}

// sendUnknownList puts the list in a field that the address does not know. Its other field is right: once the core has
// accepted the size, its refusal names the unknown one alone.
func sendUnknownList(ctx context.Context, client api.Client, address, list string) api.Answer {
	known := map[string]string{sentPauses: `"seconds":0`, noteCounts: `"title":"short"`}

	return client.Post(ctx, address, objectOf(known[address], `"unknown":`+list))
}

func limitsTheValues(ctx context.Context, witness Witness) error {
	return acceptsZerosUpTo(ctx, witness.API(), sentPauses, mostValues)
}

func acceptsMoreValuesInALargerBody(ctx context.Context, witness Witness) error {
	return acceptsZerosUpTo(ctx, witness.API(), noteCounts, 5*mostValues)
}

func acceptsZerosUpTo(ctx context.Context, client api.Client, address string, most int) error {
	// The object, its known field and the list are the three others.
	largest := most - 3

	return errors.Join(
		blamesTheUnknownList(sendUnknownList(ctx, client, address, jsonList("0", largest))),
		isTooLarge(sendUnknownList(ctx, client, address, jsonList("0", largest+1))),
	)
}

func blamesTheUnknownList(answer api.Answer) error {
	return answer.Blames("unknown: unknown_field")
}

func isTooLarge(answer api.Answer) error {
	return answer.RefusesWith(http.StatusRequestEntityTooLarge, "too_large")
}

func countsObjectsAndLists(ctx context.Context, witness Witness) error {
	return checkEach(map[string]string{
		"empty objects":             "{}",
		"empty lists":               "[]",
		"objects that hold a value": `{"a":0}`,
		"lists that hold a value":   "[0]",
	}, func(two string) error {
		const largest = (mostValues - 3) / 2

		return errors.Join(
			blamesTheUnknownList(sendUnknownList(ctx, witness.API(), sentPauses, jsonList(two, largest))),
			isTooLarge(sendUnknownList(ctx, witness.API(), sentPauses, jsonList(two, largest+1))),
		)
	})
}

// countsBeforeItReads is far over the largest number: no rule says how to count the last values of a wrong JSON.
func countsBeforeItReads(ctx context.Context, witness Witness) error {
	zeros := jsonList("0", 2*mostValues)

	return checkEach(map[string]string{
		"a JSON that is not finished":     `{"seconds":0,"unknown":` + zeros,
		"a field without a value, before": objectOf(`"seconds":`, `"unknown":`+zeros),
		"a comma without a value":         objectOf(`"seconds":0`, `"unknown":`+zeros, ""),
		"more than 64 levels, outside":    objectOf(`"seconds":0`, `"unknown":`+nestedAround(zeros)),
		"more than 64 levels, at the end": objectOf(`"seconds":0`, `"unknown":`+zeros, `"deep":`+nested(65)),
	}, func(body string) error {
		return isTooLarge(witness.API().Post(ctx, sentPauses, body))
	})
}

func nestedAround(list string) string {
	return strings.Repeat("[", 64) + list + strings.Repeat("]", 64)
}

func countsAfterABackslash(ctx context.Context, witness Witness) error {
	values := `["\\",` + jsonList("0", mostValues) + `]`

	return isTooLarge(sendUnknownList(ctx, witness.API(), sentPauses, values))
}

// countsNoSignInsideAText also writes quotes and backslashes: a core that misreads them leaves the text too early.
func countsNoSignInsideAText(ctx context.Context, witness Witness) error {
	text := strings.Repeat(`,[{"\`, 6*mostValues)

	sent, err := json.Marshal(map[string]string{"title": "signs", "text": text})
	if err != nil {
		return err
	}

	answer := witness.API().Post(ctx, noteCounts, string(sent))

	var count struct {
		TextLength int `json:"textLength"`
	}

	err = answer.Read(http.StatusOK, &count)
	if err == nil && count.TextLength != len(text) {
		err = answer.Wrong("textLength is %d, expected %d", count.TextLength, len(text))
	}

	return err
}

// limitsTheValuesOfAWebhook uses a field that the project does not know: a webhook ignores it.
func limitsTheValuesOfAWebhook(ctx context.Context, server orderServer) error {
	order, err := server.placeConfirmedOrder(ctx)
	if err != nil {
		return err
	}

	send := func(count int) api.Answer {
		data := strings.Join([]string{field("orderId", order), `"amount":1`, `"unknown":` + jsonList("0", count)}, ",")

		return server.client.Send(ctx, cardService().signedByStandard(paymentWith(data)))
	}

	// The message, its type, its data, the order, the amount and the list are the six others.
	const largest = mostValues - 6

	return errors.Join(
		isTooLarge(send(largest+1)),
		server.hasPaid(ctx, order, 0),
		send(largest).Is(http.StatusNoContent),
		server.hasPaid(ctx, order, 1),
	)
}
