package checks

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/mcp"
)

func toolProtocol() []Check {
	return []Check{
		{Says: "speaks the version of July 2026 of the protocol, and says which versions it knows",
			Rules: []string{"U9"}, Step: 15, Run: onToolServer(nil, withToolUser(speaksTheLastVersion))},
		{Says: "refuses a message whose headers, version or method the protocol does not allow",
			Rules: []string{"U9"}, Step: 15, Run: onToolServer(nil, withToolUser(refusesWrongMessages))},
		{Says: "speaks the versions of November and June 2025, which begin with a greeting",
			Rules: []string{"U9"}, Step: 15, Run: onToolServer(nil, withToolUser(speaksTheOlderVersions))},
	}
}

func knownVersions() []string { return []string{mcp.July2026, mcp.November2025, mcp.June2025} }

// cacheable is what the protocol asks in the list and in the discovery, since July 2026.
type cacheable struct {
	ResultType string   `json:"resultType"`
	TTL        *int     `json:"ttlMs"`
	CacheScope string   `json:"cacheScope"`
	Supported  []string `json:"supportedVersions"`
	// Capabilities has a field `tools` when the server has some.
	Capabilities map[string]json.RawMessage `json:"capabilities"`
}

func speaksTheLastVersion(ctx context.Context, _ keyOwner, seller application) error {
	listed, listErr := seller.askCacheable(ctx, mcp.ListOf(mcp.July2026))
	known, knownErr := seller.askCacheable(ctx, mcp.Message{Version: mcp.July2026, Method: "server/discover"})
	_, hasTools := known.Capabilities["tools"]

	if knownErr == nil && !hasTools {
		knownErr = errors.New("the server does not say that it has tools")
	}

	// Two callers do not see the same tools, so no cache between them may keep the list.
	if listErr == nil && listed.CacheScope != "private" {
		listErr = errors.New("the list of the tools is not private")
	}

	return errors.Join(listErr, knownErr, holdsExactly("the versions", known.Supported, knownVersions()))
}

func (a application) askCacheable(ctx context.Context, message mcp.Message) (cacheable, error) {
	var result cacheable

	answer := a.send(ctx, message)

	err := readResult(answer, &result)
	if err == nil && (result.ResultType != wholeResult || result.TTL == nil || *result.TTL < 0 ||
		!slices.Contains([]string{"private", "public"}, result.CacheScope)) {
		err = answer.Wrong("the result lacks resultType, ttlMs or cacheScope")
	}

	return result, err
}

// wrongMessage is a right message, with one change.
type wrongMessage struct {
	change func(*api.Request)
	status int
	code   int
}

func wrongMessages() map[string]wrongMessage {
	mismatch := func(change func(*api.Request)) wrongMessage {
		return wrongMessage{change, http.StatusBadRequest, mcp.HeaderMismatch}
	}
	without := func(header string) wrongMessage {
		return mismatch(func(sent *api.Request) { delete(sent.Headers, header) })
	}
	with := func(header, value string) wrongMessage {
		return mismatch(func(sent *api.Request) { sent.Headers[header] = value })
	}
	inBody := func(old, replacement string) func(*api.Request) {
		return func(sent *api.Request) { sent.Body = strings.Replace(sent.Body, old, replacement, 1) }
	}

	return map[string]wrongMessage{
		"no version":          without(mcp.VersionHeader),
		"no name of a method": without(mcp.MethodHeader),
		"no name of a tool":   without(mcp.NameHeader),
		"another method":      with(mcp.MethodHeader, "tools/list"),
		"another tool":        with(mcp.NameHeader, listOrders),
		"another version":     with(mcp.VersionHeader, mcp.November2025),
		"no capabilities":     {inBody(mcp.CapabilitiesField, "other"), http.StatusBadRequest, mcp.InvalidParams},
	}
}

// refusesWrongMessages orders something each time: nothing may be done.
func refusesWrongMessages(ctx context.Context, owner keyOwner, seller application) error {
	order := map[string]any{"product": "tea"}

	err := checkEach(wrongMessages(), func(wrong wrongMessage) error {
		request, err := mcp.CallOf(placeOrder, order).Request()
		if err != nil {
			return err
		}

		wrong.change(&request)

		_, err = protocolError(seller.sendRequest(ctx, request), wrong.status, wrong.code)

		return err
	})

	unknownVersion := mcp.CallOf(placeOrder, order)
	unknownVersion.Version = "2099-01-01"
	refused, versionErr := protocolError(seller.send(ctx, unknownVersion), http.StatusBadRequest, mcp.UnsupportedVersion)
	_, methodErr := protocolError(
		seller.send(ctx, mcp.Message{Version: mcp.July2026, Method: "tools/paint"}), http.StatusNotFound, mcp.MethodNotFound,
	)

	placed, readErr := owner.orders(ctx)

	return errors.Join(
		err, versionErr, methodErr, holdsExactly("the versions", refused.Data.Supported, knownVersions()),
		readErr, hasOrders(placed, 0),
	)
}

func protocolError(answer api.Answer, status, code int) (mcp.Error, error) {
	if err := answer.Is(status); err != nil {
		return mcp.Error{}, err
	}

	response, err := mcp.Read(answer)
	if err != nil {
		return mcp.Error{}, err
	}

	if response.Error == nil || response.Error.Code != code {
		return mcp.Error{}, answer.Wrong("the error is not %d", code)
	}

	return *response.Error, nil
}
