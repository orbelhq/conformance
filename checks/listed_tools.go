package checks

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/orbelhq/conformance/mcp"
	"github.com/orbelhq/conformance/program"
)

// listedTools checks what an AI reads before it chooses a tool.
func listedTools() []Check {
	return []Check{
		{Says: "gives to a tool the name of its action or of its read, the sentence of its route, and its fields",
			Rules: []string{"U1", "U5"}, Step: 15, Run: onToolServer(nil, withToolUser(describesItsTools))},
		{Says: "lists the tools that the caller can use, and no other one",
			Rules: []string{"U3"}, Step: 15, Run: onToolServer(nil, listsWhatTheCallerCanDo)},
		{Says: "lists a tool while its feature is open",
			Rules: []string{"U3", "E13"}, Step: 15, Run: onToolServer(nil, listsAToolWithItsFeature)},
		{Says: "answers 401 to the list of the tools without a caller, unless all of them are public",
			Rules: []string{"U3"}, Step: 15, Run: asksForACallerBeforeItLists},
	}
}

// toolFields are the fields of one tool. The address and the input both give some.
type toolFields struct {
	required []string
	optional []string
}

func describesItsTools(ctx context.Context, _ keyOwner, seller application) error {
	tools, err := seller.tools(ctx, mcp.July2026)
	if err != nil {
		return err
	}

	listed := map[string]mcp.Tool{}
	for _, tool := range tools {
		listed[tool.Name] = tool
	}

	if err = holdsExactly("the tools", slices.Collect(maps.Keys(listed)), toolsOfSeller()); err != nil {
		return err
	}

	return errors.Join(
		isDescribedAs(listed[placeOrder], "Places an order for the person who is signed in."),
		isDescribedAs(listed[listOrders], "Lists the orders of the person who is signed in."),
		isDescribedAs(listed[showPrices], "Shows the prices of the shop."),
		hasFields(listed[placeOrder], toolFields{[]string{"product"}, []string{"quantity", "shop"}}),
		hasFields(listed[listOrders], toolFields{nil, []string{"cursor", "limit", "product"}}),
		hasFields(listed[showOrder], toolFields{[]string{"orderId"}, nil}),
		hasFields(listed[changeQuantity], toolFields{[]string{"orderId", "quantity", "version"}, nil}),
		hasFields(listed[cancelOrder], toolFields{[]string{"orderId", "version"}, nil}),
		hasFields(listed[sendReminder], toolFields{}),
	)
}

func isDescribedAs(tool mcp.Tool, sentence string) error {
	if tool.Description != sentence {
		return fmt.Errorf("the tool %q says %q, expected %q", tool.Name, tool.Description, sentence)
	}

	return nil
}

func hasFields(tool mcp.Tool, expected toolFields) error {
	if tool.InputSchema.Type != "object" {
		return fmt.Errorf("the input of %q has the type %q, expected object", tool.Name, tool.InputSchema.Type)
	}

	return errors.Join(
		holdsExactly("the required fields of "+tool.Name, tool.InputSchema.Required, expected.required),
		holdsExactly("the fields of "+tool.Name, slices.Collect(maps.Keys(tool.InputSchema.Properties)),
			slices.Concat(expected.required, expected.optional)),
	)
}

// toolsOfSeller are those that no guard and no feature hides from a seller who is signed in.
func toolsOfSeller() []string {
	return []string{
		placeOrder, listOrders, showOrder, changeQuantity, cancelOrder, sendReminder, showPrices, listTransfers,
	}
}

// listsWhatTheCallerCanDo also asks with an API key. The transfers accept a signed request, and no simple key. A key
// is ignored on a public route, so its guard sees nobody there.
func listsWhatTheCallerCanDo(ctx context.Context, server toolServer) error {
	seller, err := server.createKeyOwner(ctx, sellerRole)
	admin, adminErr := server.createKeyOwner(ctx, adminRole)

	if err = errors.Join(err, adminErr); err != nil {
		return err
	}

	key, err := admin.createKey(ctx, keyName)
	keyTools := slices.DeleteFunc(toolsOfSeller(), func(name string) bool { return name == listTransfers })

	return errors.Join(
		err,
		seller.application().seesOnly(ctx, toolsOfSeller()...),
		admin.application().seesOnly(ctx, append(toolsOfSeller(), refundOrder, closeShop, showSales)...),
		admin.application().withAuthorization("Bearer "+key.Key).seesOnly(ctx, append(keyTools, refundOrder, closeShop)...),
		admin.changeRole(ctx, sellerRole),
		admin.application().seesOnly(ctx, toolsOfSeller()...),
	)
}

func listsAToolWithItsFeature(ctx context.Context, server toolServer) error {
	return withToolUser(func(ctx context.Context, _ keyOwner, seller application) error {
		err := errors.Join(
			seller.seesOnly(ctx, toolsOfSeller()...),
			server.changeFeature(ctx, program.OpenPreview),
			seller.seesOnly(ctx, append(toolsOfSeller(), showDiscounts)...),
		)

		_, useErr := seller.uses(ctx, showDiscounts, nil)

		return errors.Join(
			err, useErr, server.changeFeature(ctx, program.ClosePreview), seller.seesOnly(ctx, toolsOfSeller()...),
		)
	})(ctx, server)
}

func asksForACallerBeforeItLists(ctx context.Context, witness Witness) error {
	return errors.Join(
		onToolServer(nil, func(ctx context.Context, server toolServer) error {
			nobody := application{client: server.client}
			_, err := nobody.uses(ctx, showPrices, nil)

			return errors.Join(
				err,
				isUnauthenticated(nobody.send(ctx, mcp.ListOf(mcp.July2026))),
				isUnauthenticated(nobody.withAuthorization("Bearer nothing").send(ctx, mcp.ListOf(mcp.July2026))),
			)
		})(ctx, witness),
		startPublicTools(func(ctx context.Context, server toolServer) error {
			return application{client: server.client}.seesOnly(ctx, showPrices)
		})(ctx, witness),
	)
}
