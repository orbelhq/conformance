package checks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/orbelhq/conformance/mcp"
)

// greeting is the first answer of a server before July 2026.
type greeting struct {
	ProtocolVersion string                     `json:"protocolVersion"`
	Capabilities    map[string]json.RawMessage `json:"capabilities"`
	ServerInfo      struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	} `json:"serverInfo"`
}

func speaksTheOlderVersions(ctx context.Context, owner keyOwner, seller application) error {
	err := errors.Join(
		seller.worksWithVersion(ctx, mcp.November2025), seller.worksWithVersion(ctx, mcp.June2025),
		seller.isOfferedAnotherVersion(ctx),
	)
	placed, readErr := owner.orders(ctx)

	// A version that nobody knows stops an older client too.
	unknown := mcp.ListOf("2025-01-01")

	return errors.Join(
		err, readErr, hasOrders(placed, 2), seller.send(ctx, unknown).Is(http.StatusBadRequest),
	)
}

// greets sends the first message. A server can then ask for the name of the session in each request.
func (a application) greets(ctx context.Context, version string) (application, greeting, error) {
	var said greeting

	request, err := mcp.Initialize(version)
	if err != nil {
		return a, said, err
	}

	answer := a.sendRequest(ctx, request)
	err = readResult(answer, &said)

	if _, hasTools := said.Capabilities["tools"]; err == nil && (!hasTools || said.ServerInfo.Name == "" ||
		said.ServerInfo.Version == "") {
		err = answer.Wrong("the greeting lacks the tools, or the name and the version of the server")
	}

	if session := answer.Headers.Get("Mcp-Session-Id"); session != "" {
		a = a.withHeader("Mcp-Session-Id", session)
	}

	return a, said, err
}

func (a application) worksWithVersion(ctx context.Context, version string) error {
	greeted, said, err := a.greets(ctx, version)
	if err == nil && said.ProtocolVersion != version {
		err = fmt.Errorf("the server speaks %q with an application that asks for %q", said.ProtocolVersion, version)
	}

	if err != nil {
		return err
	}

	ready, err := mcp.Message{Version: version, Method: "notifications/initialized"}.Notification()
	accepted := greeted.sendRequest(ctx, ready)

	if err == nil && accepted.Body != "" {
		err = accepted.Wrong("a notification has no answer")
	}

	order := mcp.CallOf(placeOrder, map[string]any{"product": "tea"})
	order.Version = version
	result, useErr := toolResultOf(greeted.send(ctx, order))

	return errors.Join(
		err, accepted.Is(http.StatusAccepted), useErr, saysAll(result.Text(), "tea"),
		greeted.seesOnlyWith(ctx, version, toolsOfSeller()...),
		readResult(greeted.send(ctx, mcp.Message{Version: version, Method: "ping"}), &struct{}{}),
	)
}

// isOfferedAnotherVersion greets with a version that is too old: the server answers with one that it knows.
func (a application) isOfferedAnotherVersion(ctx context.Context) error {
	_, said, err := a.greets(ctx, "2024-11-05")
	if err == nil && said.ProtocolVersion != mcp.November2025 && said.ProtocolVersion != mcp.June2025 {
		err = fmt.Errorf("the server offers the version %q", said.ProtocolVersion)
	}

	return err
}
