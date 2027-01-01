package checks

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/orbelhq/conformance/api"
)

// unknownID has the form of an identifier, and nothing has it.
const unknownID = "00000000-0000-7000-8000-00000000dead"

// toolRefusal is the same wrong request, with a tool and with the address of its route.
type toolRefusal struct {
	tool      string
	arguments map[string]any
	address   api.Request
}

func toolRefusals() []Check {
	return []Check{
		{Says: "says to an AI the code, the detail and the wrong fields that it says to an application",
			Rules: []string{"U4"}, Step: 15, Run: onToolServer(nil, withToolUser(refusesLikeTheAddress))},
	}
}

// wrongToolCalls gives each refusal by what is wrong.
func wrongToolCalls() map[string]toolRefusal {
	all := map[string]toolRefusal{
		"an order that does not exist": {showOrder, map[string]any{"orderId": unknownID}, orderAt(unknownID)},
		"an identifier that is not one": {
			showOrder, map[string]any{"orderId": "not-an-order"}, orderAt("not-an-order"),
		},
	}

	for name, arguments := range map[string]map[string]any{
		"two wrong fields":     {"product": "", "quantity": 0},
		"a missing field":      {"quantity": 2},
		"an unknown field":     {"product": "tea", "colour": "red"},
		"a wrong type":         {"product": "tea", "quantity": "two"},
		"a number too large":   {"product": "tea", "quantity": json.Number("1e999")},
		"a conflict":           {"product": "moon"},
		"a field that is null": {"product": nil},
	} {
		all[name] = toolRefusal{placeOrder, arguments, api.Request{
			Method: http.MethodPost, Path: orders, Body: bodyOf(arguments),
		}}
	}

	return all
}

func orderAt(id string) api.Request {
	return api.Request{Method: http.MethodGet, Path: orders + "/" + id}
}

// bodyOf writes the fields of a tool as an application does.
func bodyOf(arguments map[string]any) string {
	written, err := json.Marshal(arguments)
	if err != nil {
		return err.Error()
	}

	return string(written)
}

func refusesLikeTheAddress(ctx context.Context, owner keyOwner, seller application) error {
	placed, err := owner.placesOrder(ctx, "tea")
	if err != nil {
		return err
	}

	err = checkEach(wrongToolCalls(), func(wrong toolRefusal) error {
		wrong.address.Headers = owner.authorization()

		said, refusalErr := seller.isRefused(ctx, wrong.tool, wrong.arguments)

		return errors.Join(refusalErr, repeatsTheRefusal(said, seller.client.Send(ctx, wrong.address)))
	})

	kept, readErr := owner.orders(ctx)
	if readErr == nil && (len(kept) != 1 || kept[0] != placed) {
		readErr = errors.New("a refused tool changed the orders")
	}

	return errors.Join(err, readErr)
}

// repeatsTheRefusal checks that the AI reads what this answer of the address says.
func repeatsTheRefusal(said string, refused api.Answer) error {
	if err := refused.Failure(); err != nil {
		return err
	}

	problem, err := refused.Problem(refused.Status)
	if err != nil {
		return err
	}

	failures := []error{saysText(said, problem.Code), saysText(said, problem.Detail)}
	for _, fault := range problem.Errors {
		failures = append(failures, saysText(said, fault.Field), saysText(said, fault.Code), saysText(said, fault.Message),
			saysNumber(said, fault.Min), saysNumber(said, fault.Max))
	}

	return errors.Join(failures...)
}

func saysNumber(said string, expected *int) error {
	if expected == nil {
		return nil
	}

	return saysAll(said, strconv.Itoa(*expected))
}

// saysText also accepts a text written in a JSON, which adds a bar before some of its characters.
func saysText(said, expected string) error {
	if strings.Contains(said, strings.Trim(quoted(expected), `"`)) {
		return nil
	}

	return saysAll(said, expected)
}
