package checks

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/mcp"
	"github.com/orbelhq/conformance/program"
)

// manyPerMinute lets this machine create a user for each message. It is no other number of an answer.
const manyPerMinute = 211

func countedTools() []Check {
	settings := program.Settings{
		"REQUESTS_PER_MINUTE": strconv.Itoa(manyPerMinute), "TRUSTED_PROXIES": "127.0.0.1",
	}

	return []Check{
		{Says: "counts one request for the list of the tools, and for each call, even to a tool that is hidden or unknown",
			Rules: []string{"U4", "U3", "H18"}, Step: 15, Run: onToolServer(settings, countsOneRequest)},
	}
}

// countedMessages gives what an application can send, by what comes of it.
func countedMessages() map[string]mcp.Message {
	all := map[string]mcp.Message{
		"the list":                             mcp.ListOf(mcp.July2026),
		"a tool that works":                    mcp.CallOf(placeOrder, map[string]any{"product": "tea"}),
		"a tool that refuses a field":          mcp.CallOf(placeOrder, map[string]any{"product": ""}),
		"a tool that finds nothing":            mcp.CallOf(showOrder, map[string]any{"orderId": unknownID}),
		"a tool without its version":           mcp.CallOf(cancelOrder, map[string]any{"orderId": unknownID}),
		"a tool without a part of its address": mcp.CallOf(showOrder, nil),
		"a public tool":                        mcp.CallOf(showPrices, nil),
		"a tool that does not exist":           mcp.CallOf("nothingLikeThis", nil),
	}

	for name, hidden := range hiddenFromSeller() {
		all["a tool hidden by "+name] = mcp.CallOf(hidden.tool, hidden.arguments)
	}

	return all
}

// countsOneRequest sends each message once for a new user, and once without a caller, from an address of its own.
func countsOneRequest(ctx context.Context, server toolServer) error {
	number := 0

	return checkEach(countedMessages(), func(message mcp.Message) error {
		number++
		nobody := application{server.client, map[string]string{"X-Forwarded-For": "203.0.113." + strconv.Itoa(number)}}

		seller, err := server.createKeyOwner(ctx, sellerRole)
		if err = errors.Join(err, awaitLongEnoughMinute(ctx)); err != nil {
			return err
		}

		return errors.Join(seller.application().countsOnce(ctx, message, profile),
			nobody.countsOnce(ctx, message, prices))
	})
}

// countsOnce sends the message, then reads at this address what remains to the same caller.
func (a application) countsOnce(ctx context.Context, message mcp.Message, address string) error {
	sent := a.send(ctx, message)
	next := a.client.Send(ctx, api.Request{Method: http.MethodGet, Path: address, Headers: a.headers})

	return errors.Join(sent.Failure(), next.Is(http.StatusOK), writesNumber(next, "RateLimit", manyPerMinute-2))
}
