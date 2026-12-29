package checks

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

// What the witness says when it fails: the failure, then its cause.
const (
	outerFailure = "The stock is unreadable."
	innerFailure = "The disk is full."
)

type expectedRequestLine struct {
	path, route, level, reason string
	status                     int
}

func (e expectedRequestLine) check(line program.Line) error {
	for name, value := range map[string]any{
		"http.request.method":       http.MethodGet,
		"http.route":                e.route,
		"url.path":                  e.path,
		"http.response.status_code": float64(e.status),
		"level":                     e.level,
	} {
		if line[name] != value {
			return fmt.Errorf("%s is %v, expected %v", name, line[name], value)
		}
	}

	if duration, isNumber := line["duration_ms"].(float64); !isNumber || duration < 0 {
		return fmt.Errorf("duration_ms is %v", line["duration_ms"])
	}

	if user, isThere := line["user.id"]; isThere {
		return fmt.Errorf("user.id is %q, and nobody is known", user)
	}

	if e.reason != "" && line["error.type"] != e.reason {
		return fmt.Errorf("error.type is %v, expected %s", line["error.type"], e.reason)
	}

	return isTraced(line)
}

func isTraced(line program.Line) error {
	for name, pattern := range map[string]string{"trace_id": `^[0-9a-f]{32}$`, "span_id": `^[0-9a-f]{16}$`} {
		text, isText := line[name].(string)
		if !isText || !regexp.MustCompile(pattern).MatchString(text) {
			return fmt.Errorf("%s is %v, expected %s", name, line[name], pattern)
		}
	}

	return nil
}

// requestLine gives the only http.request line of an answer.
func requestLine(ctx context.Context, witness Witness, answer api.Answer) (program.Line, error) {
	if answer.Failure() != nil {
		return nil, answer.Failure()
	}

	lines, err := witness.Server.Output.WaitForRequestLines(ctx, answer.RequestID)
	if err != nil {
		return nil, err
	}

	var found []program.Line

	for _, line := range lines {
		if line["event.name"] == "http.request" {
			found = append(found, line)
		}
	}

	if len(found) != 1 {
		return nil, fmt.Errorf("%d http.request lines for one request, expected 1", len(found))
	}

	return found[0], nil
}

func holdsBothCauses(line program.Line) error {
	message, isText := line["exception.message"].(string)
	if !isText || !strings.Contains(message, outerFailure) || !strings.Contains(message, innerFailure) {
		return fmt.Errorf("exception.message is %q, expected the failure and its cause", message)
	}

	return nil
}
