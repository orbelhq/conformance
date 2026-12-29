package api_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/orbelhq/conformance/api"
)

const rightProblem = `{"type":"about:blank","title":"Unprocessable Content","status":422,"code":"invalid_input",` +
	`"detail":"The request is invalid.","errors":[` +
	`{"field":"guests","code":"out_of_range","message":"must be between 1 and 50"}]}`

func answerWith(t *testing.T, format, body string) api.Answer {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(answer http.ResponseWriter, _ *http.Request) {
		answer.Header().Set("Content-Type", format)
		answer.WriteHeader(http.StatusUnprocessableEntity)

		if _, err := io.WriteString(answer, body); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(server.Close)

	return api.Client{Address: strings.TrimPrefix(server.URL, "http://")}.Get(t.Context(), "/")
}

func TestAcceptsAProblemOfRFC9457(t *testing.T) {
	t.Parallel()

	if err := answerWith(t, "application/problem+json", rightProblem).Blames("guests: out_of_range"); err != nil {
		t.Error(err)
	}
}

func TestRefusesAProblemThatLacksSomething(t *testing.T) {
	t.Parallel()

	for name, change := range map[string][2]string{
		"another type":        {"about:blank", "https://example.com"},
		"the old title":       {"Unprocessable Content", "Unprocessable Entity"},
		"another status":      {`"status":422`, `"status":400`},
		"a code in two words": {"invalid_input", "Invalid input"},
		"no detail":           {"The request is invalid.", ""},
		"another field":       {`"field":"guests"`, `"field":"note"`},
		"another fault":       {"out_of_range", "wrong_type"},
		"no message":          {"must be between 1 and 50", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			body := strings.Replace(rightProblem, change[0], change[1], 1)
			if answerWith(t, "application/problem+json", body).Blames("guests: out_of_range") == nil {
				t.Errorf("accepted: %s", body)
			}
		})
	}
}

func TestRefusesAProblemThatSaysItIsPlainJSON(t *testing.T) {
	t.Parallel()

	if answerWith(t, "application/json", rightProblem).Refuses(http.StatusUnprocessableEntity) == nil {
		t.Error("application/json is accepted for an error")
	}
}
