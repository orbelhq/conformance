package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/mcp"
)

// storedOrder is an order, as the address of the API shows it.
type storedOrder struct {
	ID       string  `json:"id"`
	Product  string  `json:"product"`
	Quantity int     `json:"quantity"`
	Shop     *string `json:"shop"`
	Version  int     `json:"version"`
}

func toolCalls() []Check {
	return []Check{
		{Says: "does with a tool what the address of its route does, for the caller",
			Rules: []string{"U4", "U1"}, Step: 15, Run: onToolServer(nil, withToolUser(doesWhatTheRouteDoes))},
		{Says: "counts a tool in the limit of its route, and says how many seconds to wait",
			Rules: []string{"U4", "H19"}, Step: 15, Run: onToolServer(nil, withToolUser(countsInTheLimitOfTheRoute))},
		{Says: "passes a tool through the middleware of its route",
			Rules: []string{"U4", "E20"}, Step: 15, Run: onToolServer(nil, passesTheMiddleware)},
		{Says: "says only that something went wrong when a tool fails",
			Rules: []string{"U4"}, Step: 15, Run: onToolServer(nil, hidesWhyAToolFails)},
	}
}

func (o keyOwner) orders(ctx context.Context) ([]storedOrder, error) {
	return listOf[storedOrder](ctx, o.user, orders)
}

// placesOrder uses the address, not the tool.
func (o keyOwner) placesOrder(ctx context.Context, product string) (storedOrder, error) {
	var placed storedOrder

	return placed, o.send(ctx, http.MethodPost, orders, objectOf(field("product", product))).
		Read(http.StatusCreated, &placed)
}

func doesWhatTheRouteDoes(ctx context.Context, owner keyOwner, seller application) error {
	said, err := seller.uses(ctx, placeOrder, map[string]any{"product": "green tea", "shop": "north"})
	placed, readErr := owner.orders(ctx)

	if err = errors.Join(err, readErr); err != nil {
		return err
	}

	if len(placed) != 1 || placed[0].Product != "green tea" || placed[0].Quantity != 1 ||
		placed[0].Shop == nil || *placed[0].Shop != "north" {
		return fmt.Errorf("the orders are %+v, expected one green tea for the shop north", placed)
	}

	other, err := owner.placesOrder(ctx, "black coffee")
	listed, listErr := seller.uses(ctx, listOrders, map[string]any{"product": "black coffee"})
	shown, showErr := seller.uses(ctx, showOrder, map[string]any{"orderId": other.ID})

	return errors.Join(
		err, listErr, showErr,
		saysAll(said, placed[0].ID, "green tea", "north"), saysAll(listed, other.ID),
		saysAll(shown, other.ID, "black coffee"), saysNone(listed, placed[0].ID),
	)
}

// saysAll checks what the AI reads. The rules do not say how the words are arranged.
func saysAll(text string, expected ...string) error {
	for _, word := range expected {
		if !strings.Contains(text, word) {
			return fmt.Errorf("the AI does not read %q: %.800s", word, text)
		}
	}

	return nil
}

func saysNone(text string, refused ...string) error {
	for _, word := range refused {
		if strings.Contains(text, word) {
			return fmt.Errorf("the AI reads %q: %.800s", word, text)
		}
	}

	return nil
}

// countsInTheLimitOfTheRoute uses the address, then the tool: the route accepts two requests in a minute.
func countsInTheLimitOfTheRoute(ctx context.Context, owner keyOwner, seller application) error {
	if err := awaitLongEnoughMinute(ctx); err != nil {
		return err
	}

	byAddress := owner.send(ctx, http.MethodPost, reminders, "").Is(http.StatusNoContent)
	_, err := seller.uses(ctx, sendReminder, nil)
	said, refusalErr := seller.isRefused(ctx, sendReminder, nil)

	return errors.Join(
		byAddress, err, refusalErr, saysTheSecondsToWait(said, owner.send(ctx, http.MethodPost, reminders, "")),
	)
}

// saysTheSecondsToWait reads how long the address asks to wait just after: the rules do not name the field of a tool.
func saysTheSecondsToWait(said string, next api.Answer) error {
	if err := saysWhenToComeBack(next); err != nil {
		return err
	}

	// The tool answered a little before, so it can say one or two seconds more.
	seconds, err := strconv.Atoi(next.Headers.Get("Retry-After"))
	expected := fmt.Sprintf(`\b(%d|%d|%d)\b`, seconds, seconds+1, seconds+2)

	if err == nil && !regexp.MustCompile(expected).MatchString(said) {
		err = fmt.Errorf("the AI does not read that it must wait for %d seconds: %.800s", seconds, said)
	}

	return errors.Join(err, saysAll(said, "too_many_requests"))
}

func passesTheMiddleware(ctx context.Context, server toolServer) error {
	return withToolUser(func(ctx context.Context, _ keyOwner, seller application) error {
		_, err := seller.uses(ctx, sendReminder, nil)

		return errors.Join(err, waitForLines(ctx, server.process, eventLines{"reminder.received", "info", 1}))
	})(ctx, server)
}

// hidesWhyAToolFails uses a tool whose action stops with an error that nobody expects.
func hidesWhyAToolFails(ctx context.Context, server toolServer) error {
	admin, err := server.createKeyOwner(ctx, adminRole)
	if err != nil {
		return err
	}

	// The rules do not say if the result or the protocol holds the failure.
	failed := admin.application().call(ctx, closeShop, nil)

	return errors.Join(
		isToolFailure(failed), saysAll(failed.Body, "Something went wrong."), saysNone(failed.Body, "blue door"),
	)
}

func isToolFailure(answer api.Answer) error {
	response, err := mcp.Read(answer)
	if err != nil || response.Error != nil {
		return err
	}

	return isToolRefusal(answer)
}
