package checks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/mcp"
	"github.com/orbelhq/conformance/program"
)

// hiddenCall uses a tool that the caller cannot see.
type hiddenCall struct {
	tool      string
	arguments map[string]any
}

func hiddenTools() []Check {
	return []Check{
		{Says: "answers the same for a tool that the caller cannot use and for one that does not exist",
			Rules: []string{"U3"}, Step: 15, Run: onToolServer(nil, hidesToolsFromEachCaller)},
		{Says: "answers the same for a hidden tool and for one that does not exist after too many requests",
			Rules: []string{"U3", "H18"}, Step: 15, Run: onToolServer(
				program.Settings{"REQUESTS_PER_MINUTE": fmt.Sprint(perMinute)}, withToolUser(hidesToolsAfterTheLimit))},
		{Says: "does not do the work of another route whose address fits the fields of a tool",
			Rules: []string{"U4"}, Step: 15, Run: onToolServer(nil, staysOnItsRoute)},
	}
}

// hiddenFromSeller gives each tool by what hides it. Each call stops at another step of its route.
func hiddenFromSeller() map[string]hiddenCall {
	refundOf := func(id string, amount any) hiddenCall {
		return hiddenCall{refundOrder, map[string]any{"orderId": id, "amount": amount}}
	}

	return map[string]hiddenCall{
		"a guard":                            {closeShop, nil},
		"a guard, with an unknown field":     {closeShop, map[string]any{"door": "north"}},
		"a guard, with right fields":         refundOf(unknownID, 5),
		"a guard, with a wrong field":        refundOf(unknownID, "five"),
		"a guard, with a number too large":   refundOf(unknownID, json.Number("1e999")),
		"a guard, without the order":         {refundOrder, map[string]any{"amount": 5}},
		"a guard, at the address of another": refundOf("last", 5),
		"a closed feature":                   {showDiscounts, nil},
		"a guard, on a public route":         {showSales, nil},
		"a route that is not a tool":         {"countOrders", nil},
	}
}

func hidesToolsFromEachCaller(ctx context.Context, server toolServer) error {
	seller, sellerErr := server.createKeyOwner(ctx, sellerRole)
	admin, adminErr := server.createKeyOwner(ctx, adminRole)

	if err := errors.Join(sellerErr, adminErr); err != nil {
		return err
	}

	key, err := admin.createKey(ctx, keyName)
	withKey := admin.application().withAuthorization("Bearer " + key.Key)
	forNobody := hiddenFromSeller()
	forNobody["a route for signed in users"] = hiddenCall{placeOrder, map[string]any{"product": "tea"}}
	forNobody["a route with a limit of its own"] = hiddenCall{sendReminder, nil}

	return errors.Join(
		err,
		seller.application().seesNone(ctx, hiddenFromSeller()),
		application{client: server.client}.seesNone(ctx, forNobody),
		withKey.seesNone(ctx, map[string]hiddenCall{
			"a route that a signed request opens": {listTransfers, nil},
			"a public route that ignores the key": {showSales, nil},
		}),
	)
}

func (a application) seesNone(ctx context.Context, hidden map[string]hiddenCall) error {
	return checkEach(hidden, func(one hiddenCall) error {
		hidden, unknown := a.call(ctx, one.tool, one.arguments), a.call(ctx, one.unknown().tool, one.arguments)

		return errors.Join(isToolRefusal(hidden), isToolRefusal(unknown), one.looksUnknown(hidden, unknown))
	})
}

// unknown gives the same call to a tool that does not exist. Its name has the same length.
func (c hiddenCall) unknown() hiddenCall {
	letters := []byte(c.tool)
	slices.Reverse(letters)

	return hiddenCall{string(letters), c.arguments}
}

// looksUnknown compares two refusals. Only the name of the tool, which the caller wrote, can change.
func (c hiddenCall) looksUnknown(hidden, unknown api.Answer) error {
	body := strings.ReplaceAll(hidden.Body, c.tool, c.unknown().tool)
	if hidden.Status != unknown.Status || body != unknown.Body {
		return hidden.Wrong("a tool that does not exist answers %d: %s", unknown.Status, unknown.Body)
	}

	return errors.Join(
		holdsExactly("the headers", headerNamesOf(hidden), headerNamesOf(unknown)),
		hidden.CheckHeader("WWW-Authenticate", unknown.Headers.Get("WWW-Authenticate")),
		hidden.CheckHeader("RateLimit-Policy", unknown.Headers.Get("RateLimit-Policy")),
	)
}

func headerNamesOf(answer api.Answer) []string {
	return slices.Collect(maps.Keys(answer.Headers))
}

// isToolRefusal accepts the three places where the protocol can refuse: the status, the message and the result.
func isToolRefusal(answer api.Answer) error {
	switch {
	case answer.Failure() != nil:
		return answer.Failure()
	case answer.Status >= http.StatusInternalServerError:
		return answer.Wrong("the status is %d, which is no refusal", answer.Status)
	case answer.Status >= http.StatusBadRequest:
		return nil
	}

	response, err := mcp.Read(answer)
	if err != nil || response.Error != nil {
		return err
	}

	result, err := toolResultOf(answer)
	if err == nil && !result.IsError {
		err = answer.Wrong("the tool is not refused")
	}

	return err
}

func hidesToolsAfterTheLimit(ctx context.Context, owner keyOwner, seller application) error {
	if err := awaitLongEnoughMinute(ctx); err != nil {
		return err
	}

	for range perMinute {
		if err := owner.opensProfileWith(ctx, owner.token); err != nil {
			return err
		}
	}

	said, err := seller.isRefused(ctx, placeOrder, map[string]any{"product": "tea"})

	next := owner.send(ctx, http.MethodGet, profile, "")

	return errors.Join(err, saysTheSecondsToWait(said, next), checkEach(hiddenFromSeller(), func(one hiddenCall) error {
		hidden, unknown := seller.call(ctx, one.tool, one.arguments), seller.call(ctx, one.unknown().tool, one.arguments)

		return errors.Join(
			isToolRefusal(hidden), isToolRefusal(unknown), one.looksUnknown(withoutSeconds(hidden), withoutSeconds(unknown)),
		)
	}))
}

// withoutSeconds takes out of a refusal the time to wait, which changes between two requests.
func withoutSeconds(answer api.Answer) api.Answer {
	answer.Body = regexp.MustCompile(`\b([1-9]|[1-5][0-9]|60)\b`).ReplaceAllString(answer.Body, "N")

	return answer
}

// staysOnItsRoute gives to the refund of one order the word that the address of another route holds in its place.
func staysOnItsRoute(ctx context.Context, server toolServer) error {
	admin, err := server.createKeyOwner(ctx, adminRole)
	if err != nil {
		return err
	}

	_, refusalErr := admin.application().isRefused(ctx, refundOrder, map[string]any{"orderId": "last", "amount": 5})
	_, useErr := admin.application().uses(ctx, refundOrder, map[string]any{"orderId": unknownID, "amount": 5})

	return errors.Join(
		refusalErr, useErr,
		admin.send(ctx, http.MethodPost, orders+"/last/refund", `{"amount":5}`).Is(http.StatusNoContent),
	)
}
