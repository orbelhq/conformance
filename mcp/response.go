package mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"strings"

	"github.com/orbelhq/conformance/api"
)

// The errors of the protocol that a check expects.
const (
	MethodNotFound     = -32601
	InvalidParams      = -32602
	HeaderMismatch     = -32020
	UnsupportedVersion = -32022
)

// Response is what the protocol answers to one request.
type Response struct {
	Version string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *Error          `json:"error"`
}

// Error refuses a request of the protocol.
type Error struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    struct {
		Supported []string `json:"supported"`
	} `json:"data"`
}

// Tool is what an AI reads before it chooses.
type Tool struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	InputSchema Schema `json:"inputSchema"`
}

// Schema is the part of a JSON Schema that says the fields of a tool.
type Schema struct {
	Type       string                     `json:"type"`
	Properties map[string]json.RawMessage `json:"properties"`
	Required   []string                   `json:"required"`
}

// ToolResult is what an AI reads after it used a tool.
type ToolResult struct {
	// Type says since July 2026 that the result is whole.
	Type    string `json:"resultType"`
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	IsError bool `json:"isError"`
}

// Text joins what the AI reads.
func (r ToolResult) Text() string {
	var texts []string

	for _, one := range r.Content {
		texts = append(texts, one.Text)
	}

	return strings.Join(texts, "\n")
}

// Read gives the response of an answer, which is one JSON, or a stream of events that ends with it.
func Read(answer api.Answer) (Response, error) {
	var response Response

	if err := answer.Failure(); err != nil {
		return response, err
	}

	body, err := lastMessage(answer)
	if err == nil {
		err = json.Unmarshal([]byte(body), &response)
	}

	if err != nil {
		return response, answer.Wrong("the answer is not a message of the protocol: %w", err)
	}

	if response.Version != jsonRPC {
		return response, answer.Wrong("jsonrpc is %q, expected %s", response.Version, jsonRPC)
	}

	if string(response.ID) != fmt.Sprint(messageID) {
		return response, answer.Wrong("the identifier is %s, expected %d", response.ID, messageID)
	}

	if (response.Error == nil) == (len(response.Result) == 0) {
		return response, answer.Wrong("the answer must have either a result or an error")
	}

	return response, nil
}

func lastMessage(answer api.Answer) (string, error) {
	kind, _, err := mime.ParseMediaType(answer.Headers.Get("Content-Type"))

	switch {
	case err != nil:
		return "", err
	case kind == "application/json":
		return answer.Body, nil
	case kind == "text/event-stream":
		return lastEvent(answer.Body)
	default:
		return "", fmt.Errorf("Content-Type is %q", kind)
	}
}

// lastEvent reads the data of the last event: the ones before it are notifications.
func lastEvent(stream string) (string, error) {
	last := ""

	for event := range strings.SplitSeq(strings.ReplaceAll(stream, "\r\n", "\n"), "\n\n") {
		data := dataOf(event)
		if len(data) > 0 {
			last = strings.Join(data, "\n")
		}
	}

	if last == "" {
		return "", errors.New("the stream has no event")
	}

	return last, nil
}

func dataOf(event string) []string {
	var data []string

	for line := range strings.Lines(event) {
		if text, isData := strings.CutPrefix(strings.TrimSuffix(line, "\n"), "data:"); isData {
			data = append(data, strings.TrimPrefix(text, " "))
		}
	}

	return data
}
