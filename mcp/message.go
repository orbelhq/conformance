// Package mcp speaks the Model Context Protocol, as the application of an AI does.
package mcp

import (
	"encoding/json"
	"maps"
	"net/http"

	"github.com/orbelhq/conformance/api"
)

// The versions of the protocol that a core speaks.
const (
	July2026     = "2026-07-28"
	November2025 = "2025-11-25"
	June2025     = "2025-06-18"
)

const (
	// Path is where an API answers to an AI.
	Path = "/mcp"
	// VersionHeader says the version of the protocol of each request.
	VersionHeader = "Mcp-Protocol-Version"
	// MethodHeader repeats the method of the body, since July 2026.
	MethodHeader = "Mcp-Method"
	// NameHeader repeats the tool of the body, since July 2026.
	NameHeader = "Mcp-Name"

	// CapabilitiesField is a part of what each request must hold, since July 2026.
	CapabilitiesField = "io.modelcontextprotocol/clientCapabilities"

	jsonRPC   = "2.0"
	messageID = 7
)

// Message asks for one method of the protocol.
type Message struct {
	Version string
	Method  string
	Params  map[string]any
}

// CallOf asks for a tool, in the last version of the protocol.
func CallOf(tool string, arguments map[string]any) Message {
	if arguments == nil {
		arguments = map[string]any{}
	}

	return Message{July2026, "tools/call", map[string]any{"name": tool, "arguments": arguments}}
}

// ListOf asks for the tools, in this version of the protocol.
func ListOf(version string) Message {
	return Message{version, "tools/list", map[string]any{}}
}

// Request writes the message as this version asks.
func (m Message) Request() (api.Request, error) {
	headers := map[string]string{"Accept": "application/json, text/event-stream", VersionHeader: m.Version}
	params := map[string]any{}

	maps.Copy(params, m.Params)

	if m.Version >= July2026 {
		headers[MethodHeader] = m.Method
		params["_meta"] = map[string]any{
			"io.modelcontextprotocol/protocolVersion": m.Version,
			"io.modelcontextprotocol/clientInfo":      applicationInfo(),
			CapabilitiesField:                         map[string]any{},
		}

		if name, isText := params["name"].(string); isText {
			headers[NameHeader] = name
		}
	}

	return request(map[string]any{"jsonrpc": jsonRPC, "id": messageID, "method": m.Method, "params": params}, headers)
}

// Notification writes the message without an identifier: it waits for no answer.
func (m Message) Notification() (api.Request, error) {
	return request(map[string]any{"jsonrpc": jsonRPC, "method": m.Method}, map[string]string{
		"Accept": "application/json, text/event-stream", VersionHeader: m.Version,
	})
}

// Initialize is the first request of an application before July 2026. It has no header for its version yet.
func Initialize(version string) (api.Request, error) {
	first, err := Message{version, "initialize", map[string]any{
		"protocolVersion": version, "capabilities": map[string]any{}, "clientInfo": applicationInfo(),
	}}.Request()
	delete(first.Headers, VersionHeader)

	return first, err
}

func applicationInfo() map[string]any {
	return map[string]any{"name": "conformance", "version": "1.0.0"}
}

func request(body map[string]any, headers map[string]string) (api.Request, error) {
	written, err := json.Marshal(body)

	return api.Request{Method: http.MethodPost, Path: Path, Body: string(written), Headers: headers}, err
}
