package checks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

const (
	longestValue = 1024
	longestLine  = 4096
)

func logContents() []Check {
	return []Check{
		{Says: "never writes what a caller sent in secret",
			Rules: []string{"O6", "P9", "X2", "P3"}, Step: 3, Run: writesNoSecret},
		{Says: "keeps a value that looks like a log inside of its field",
			Rules: []string{"O8", "X2"}, Step: 3, Run: preventsLogInjection},
		{Says: "cuts a long value and a long line, and says it", Rules: []string{"O8"}, Step: 3, Run: cutsLongLines},
	}
}

func requestsWithSecrets() []api.Request {
	secrets := map[string]string{
		"Authorization": "Bearer token-zebra", "Cookie": "session=cookie-zebra",
	}

	return []api.Request{
		{
			Method:  http.MethodPost,
			Path:    visits,
			Headers: secrets,
			Body:    visitBody(field("email", "ada-zebra@example.com"), field("note", "note-zebra")),
		},
		{
			Method:  http.MethodPost,
			Path:    visits,
			Headers: secrets,
			Body:    visitBody(field("email", "wrong-zebra"), `"guests":0`),
		},
		{Method: http.MethodPost, Path: failures, Headers: secrets, Body: `{"text":"argument-zebra"}`},
		{Method: http.MethodPost, Path: visits, Headers: secrets, Body: `{"phones":["+336zebra"`},
		{Method: http.MethodGet, Path: countries + "FR?guests=query-zebra", Headers: secrets},
	}
}

func writesNoSecret(ctx context.Context, witness Witness) error {
	for _, request := range requestsWithSecrets() {
		answer := witness.API().Send(ctx, request)
		if answer.Failure() != nil {
			return answer.Failure()
		}

		lines, err := witness.Server.Output.WaitForRequestLines(ctx, answer.RequestID)
		if err != nil {
			return err
		}

		if err := holdsNoSecret(lines); err != nil {
			return fmt.Errorf("%s %s: %w", request.Method, request.Path, err)
		}
	}

	if strings.Contains(witness.Server.Output.Errors(), "zebra") {
		return errors.New("a secret is in the error output")
	}

	return nil
}

func holdsNoSecret(lines []program.Line) error {
	for _, line := range lines {
		if strings.Contains(fmt.Sprint(line), "zebra") {
			return fmt.Errorf("a line shows what the caller sent: %v", line)
		}
	}

	return nil
}

func preventsLogInjection(ctx context.Context, witness Witness) error {
	text := "hello\r\n" + `{"level":"error","event.name":"false_line"}` + "\n" + `","admin":"true`

	answer := witness.API().Post(ctx, remarks, "{"+field("text", text)+"}")
	if err := answer.Is(http.StatusNoContent); err != nil {
		return err
	}

	lines, err := witness.Server.Output.WaitForRequestLines(ctx, answer.RequestID)
	if err != nil {
		return err
	}

	for _, line := range lines {
		if line["admin"] != nil {
			return fmt.Errorf("the value added a field: %v", line)
		}

		if line["event.name"] == "remark.info" && line["remark.text"] != text {
			return fmt.Errorf("remark.text is %q, expected %q", line["remark.text"], text)
		}
	}

	all, err := witness.Server.Output.Lines()
	for _, line := range all {
		if line["event.name"] == "false_line" {
			err = errors.New("the value made a line of its own")
		}
	}

	return err
}

func cutsLongLines(ctx context.Context, witness Witness) error {
	for _, sent := range []api.Request{
		{Method: http.MethodPost, Path: remarks, Body: "{" + field("text", strings.Repeat("é", 5_000)) + "}"},
		{Method: http.MethodPost, Path: failures, Body: `{"text":"hello"}`},
		{Method: http.MethodGet, Path: countries + strings.Repeat("a", 3_000)},
	} {
		answer := witness.API().Send(ctx, sent)
		if answer.Failure() != nil {
			return answer.Failure()
		}

		if _, err := witness.Server.Output.WaitForRequestLines(ctx, answer.RequestID); err != nil {
			return err
		}

		if err := isTruncated(witness.Server.Output.Logs(), answer.RequestID); err != nil {
			return fmt.Errorf("%s: %w", answer.RequestID, err)
		}
	}

	return nil
}

// isTruncated checks the lines of a request as they were written: at least one was cut, and says it.
func isTruncated(written []string, request string) error {
	isCut := false

	for _, text := range written {
		if !strings.Contains(text, request) {
			continue
		}

		if len(text) > longestLine {
			return fmt.Errorf("a line has %d bytes, expected %d at most", len(text), longestLine)
		}

		var line program.Line
		if err := json.Unmarshal([]byte(text), &line); err != nil {
			return err
		}

		isCut = isCut || line["truncated"] == true

		if err := hasShortValues(line); err != nil {
			return err
		}
	}

	if !isCut {
		return errors.New("no line says truncated")
	}

	return nil
}

func hasShortValues(line program.Line) error {
	for name, value := range line {
		// The stack of a failure has the rest of the line for itself.
		if text, isText := value.(string); isText && len(text) > longestValue && name != "exception.stacktrace" {
			return fmt.Errorf("%s has %d bytes, expected %d at most", name, len(text), longestValue)
		}
	}

	return nil
}
