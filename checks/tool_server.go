package checks

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/mcp"
	"github.com/orbelhq/conformance/program"
)

// The tools of the witness `mcp`. WITNESS.md describes their routes.
const (
	placeOrder     = "placeOrder"
	listOrders     = "listOrders"
	showOrder      = "showOrder"
	changeQuantity = "changeQuantity"
	cancelOrder    = "cancelOrder"
	refundOrder    = "refundOrder"
	sendReminder   = "sendReminder"
	closeShop      = "closeShop"
	showPrices     = "showPrices"
	showSales      = "showSales"
	showDiscounts  = "showDiscounts"
	listTransfers  = "listTransfers"
)

// wholeResult is the type of a result that waits for nothing more, since July 2026.
const wholeResult = "complete"

// mcpPackage gives the checks of the package `mcp`.
func mcpPackage() []Check {
	return slices.Concat(
		toolStarts(), listedTools(), toolCalls(), toolRefusals(), versionedTools(), hiddenTools(), countedTools(),
		toolCallers(), toolWebsites(), toolProtocol(), companyTools(),
	)
}

// toolServer is a running server of the witness `mcp`, which is the one of `api-keys` with orders and tools.
type toolServer struct {
	apiKeyServer
}

func onMCPWitness(run func(context.Context, Witness) error) func(context.Context, Witness) error {
	return onWitnessIn("mcp", run)
}

// onToolServer gives a check its own server on a new SQLite file.
func onToolServer(
	settings program.Settings, run func(context.Context, toolServer) error,
) func(context.Context, Witness) error {
	return onMCPWitness(onSQLiteProject(withAPIKeyServer(settings, func(ctx context.Context, server apiKeyServer) error {
		return run(ctx, toolServer{server})
	})))
}

// withToolUser gives a check a seller, and the application of an AI that acts for this seller.
func withToolUser(run func(context.Context, keyOwner, application) error) func(context.Context, toolServer) error {
	return func(ctx context.Context, server toolServer) error {
		seller, err := server.createKeyOwner(ctx, sellerRole)
		if err != nil {
			return err
		}

		return run(ctx, seller, seller.application())
	}
}

// application is the program in which a person speaks with an AI. Its headers say for whom it acts.
type application struct {
	client  api.Client
	headers map[string]string
}

func (u user) application() application {
	return application{u.client, u.authorization()}
}

// withAuthorization gives the same application, which acts for somebody else.
func (a application) withAuthorization(authorization string) application {
	return a.withHeader("Authorization", authorization)
}

// withHeader gives the same application, which sends this header too.
func (a application) withHeader(name, value string) application {
	headers := map[string]string{name: value}

	for other, sent := range a.headers {
		if other != name {
			headers[other] = sent
		}
	}

	return application{a.client, headers}
}

func (a application) send(ctx context.Context, message mcp.Message) api.Answer {
	request, err := message.Request()
	if err != nil {
		return api.Failed(err)
	}

	return a.sendRequest(ctx, request)
}

func (a application) sendRequest(ctx context.Context, request api.Request) api.Answer {
	maps.Copy(request.Headers, a.headers)

	return a.client.Send(ctx, request)
}

func (a application) call(ctx context.Context, tool string, arguments map[string]any) api.Answer {
	return a.send(ctx, mcp.CallOf(tool, arguments))
}

// uses a tool, which must do what it is for, and gives what the AI reads.
func (a application) uses(ctx context.Context, tool string, arguments map[string]any) (string, error) {
	answer := a.call(ctx, tool, arguments)

	result, err := wholeToolResultOf(answer)
	if err == nil && result.IsError {
		err = answer.Wrong("the tool %s is refused", tool)
	}

	return result.Text(), err
}

// isRefused uses a tool, which must refuse, and gives what the AI reads.
func (a application) isRefused(ctx context.Context, tool string, arguments map[string]any) (string, error) {
	answer := a.call(ctx, tool, arguments)

	result, err := wholeToolResultOf(answer)
	if err == nil && (!result.IsError || result.Text() == "") {
		err = answer.Wrong("the tool %s does not say that it refuses", tool)
	}

	return result.Text(), err
}

func wholeToolResultOf(answer api.Answer) (mcp.ToolResult, error) {
	result, err := toolResultOf(answer)
	if err == nil && result.Type != wholeResult {
		err = answer.Wrong("resultType is %q, expected %s", result.Type, wholeResult)
	}

	return result, err
}

func toolResultOf(answer api.Answer) (mcp.ToolResult, error) {
	var result mcp.ToolResult

	return result, readResult(answer, &result)
}

func readResult(answer api.Answer, into any) error {
	if err := answer.Is(http.StatusOK); err != nil {
		return err
	}

	response, err := mcp.Read(answer)
	if err != nil {
		return err
	}

	if response.Error != nil {
		return answer.Wrong("the protocol refuses the request")
	}

	if err = json.Unmarshal(response.Result, into); err != nil {
		return answer.Wrong("the result has not the shape of the protocol: %w", err)
	}

	return nil
}

// holdsExactly compares two lists, in any order.
func holdsExactly(what string, found, expected []string) error {
	if !slices.Equal(slices.Sorted(slices.Values(found)), slices.Sorted(slices.Values(expected))) {
		return fmt.Errorf("%s are %q, expected %q", what, found, expected)
	}

	return nil
}
