package mcp_test

import (
	"net/http"
	"testing"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/mcp"
)

func answerOf(kind, body string) api.Answer {
	return api.Answer{Status: http.StatusOK, Headers: http.Header{"Content-Type": {kind}}, Body: body}
}

func TestReadsTheLastMessageOfAnAnswer(t *testing.T) {
	t.Parallel()

	const message = `{"jsonrpc":"2.0","id":7,"result":{"tools":[]}}`

	for name, answer := range map[string]api.Answer{
		"one JSON": answerOf("application/json; charset=utf-8", message),
		"a stream": answerOf("text/event-stream", ": wait\n\ndata: {\"method\":\"notifications/progress\"}\n\n"+
			"event: message\r\ndata: {\"jsonrpc\":\"2.0\",\"id\":7,\r\ndata:\"result\":{\"tools\":[]}}\r\n\r\n"),
	} {
		response, err := mcp.Read(answer)
		if err != nil || string(response.Result) != `{"tools":[]}` {
			t.Errorf("%s gives %s: %v", name, response.Result, err)
		}
	}
}

func TestRefusesAnAnswerThatIsNotOfTheProtocol(t *testing.T) {
	t.Parallel()

	for name, answer := range map[string]api.Answer{
		"another identifier":       answerOf("application/json", `{"jsonrpc":"2.0","id":8,"result":{}}`),
		"neither result nor error": answerOf("application/json", `{"jsonrpc":"2.0","id":7}`),
		"both":                     answerOf("application/json", `{"jsonrpc":"2.0","id":7,"result":{},"error":{"code":1}}`),
		"another version":          answerOf("application/json", `{"jsonrpc":"1.0","id":7,"result":{}}`),
		"a page":                   answerOf("text/html", `{"jsonrpc":"2.0","id":7,"result":{}}`),
		"an empty stream":          answerOf("text/event-stream", ": wait\n\n"),
	} {
		if _, err := mcp.Read(answer); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}
