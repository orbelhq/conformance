package checks

import (
	"context"
	"fmt"
	"net/http"
	"regexp"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

func logs() []Check {
	return []Check{
		{Says: "writes flat JSON lines, each with the fields of every line",
			Rules: []string{"O1", "O2", "P9"}, Step: 3, Run: onServer(withServiceName(), writesFlatLines)},
		{Says: "writes one line for a request, with its route, status and time",
			Rules: []string{"O3"}, Step: 3, Run: writesOneLineForEachRequest},
		{Says: "writes what an installed package logs, under the name library.message",
			Rules: []string{"O1"}, Step: 3, Run: writesLibraryMessages},
		{Says: "writes a failure once, with every cause", Rules: []string{"O4"}, Step: 3, Run: writesAFailureOnce},
	}
}

func withServiceName() program.Settings {
	return program.Settings{"SERVICE_NAME": "witness", "SERVICE_VERSION": "4.0.0-test"}
}

func writesFlatLines(ctx context.Context, server *program.Server) error {
	client := api.Client{Address: server.Address}

	for _, path := range []string{countries + "FR", countries + "XX", unknownPlace, unwritable} {
		answer := client.Get(ctx, path)
		if _, err := server.Output.WaitForRequestLines(ctx, answer.RequestID); err != nil {
			return err
		}
	}

	lines, err := server.Output.Lines()
	if err != nil {
		return err
	}

	for _, line := range lines {
		if err := isComplete(line); err != nil {
			return fmt.Errorf("%w: %v", err, line)
		}
	}

	return nil
}

func isComplete(line program.Line) error {
	for name, pattern := range map[string]string{
		"timestamp":                   `^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d{3}Z$`,
		"level":                       `^(debug|info|warn|error)$`,
		"message":                     `.`,
		"event.name":                  `.`,
		"service.name":                `^witness$`,
		"service.version":             `^4\.0\.0-test$`,
		"deployment.environment.name": `^production$`,
	} {
		text, isText := line[name].(string)
		if !isText || !regexp.MustCompile(pattern).MatchString(text) {
			return fmt.Errorf("%s is %v, expected %s", name, line[name], pattern)
		}
	}

	for name, value := range line {
		switch value.(type) {
		case map[string]any, []any:
			return fmt.Errorf("%s is not flat", name)
		}
	}

	return nil
}

func writesOneLineForEachRequest(ctx context.Context, witness Witness) error {
	return checkEach(map[string]expectedRequestLine{
		"success": {path: countries + "FR", route: countries + "{countryCode}", status: http.StatusOK, level: "info"},
		"refusal": {
			path:   countries + "XX",
			route:  countries + "{countryCode}",
			status: http.StatusConflict,
			level:  "info",
			reason: "country_closed",
		},
		"failure": {path: unwritable, route: unwritable, status: http.StatusInternalServerError, level: "error"},
	}, func(expected expectedRequestLine) error {
		line, err := requestLine(ctx, witness, witness.API().Get(ctx, expected.path))
		if err != nil {
			return err
		}

		return expected.check(line)
	})
}

func writesLibraryMessages(ctx context.Context, witness Witness) error {
	answer := witness.API().Post(ctx, libraryMessages, "")
	if err := answer.Is(http.StatusNoContent); err != nil {
		return err
	}

	lines, err := witness.Server.Output.WaitForRequestLines(ctx, answer.RequestID)
	if err != nil {
		return err
	}

	for _, line := range lines {
		if line["event.name"] == "library.message" && line["level"] == "warn" && line["message"] == "Library message" {
			return nil
		}
	}

	return fmt.Errorf("no line library.message has the level and the message of the library: %v", lines)
}

func writesAFailureOnce(ctx context.Context, witness Witness) error {
	lines, err := witness.Server.Output.WaitForRequestLines(
		ctx,
		witness.API().Post(ctx, failures, `{"text":"hello"}`).RequestID,
	)
	if err != nil {
		return err
	}

	failure, err := failureIn(lines)
	if err != nil {
		return err
	}

	return holdsBothCauses(failure)
}

// failureIn gives the only line that tells why a request failed.
func failureIn(lines []program.Line) (program.Line, error) {
	var failed []program.Line

	for _, line := range lines {
		if line["event.name"] == "exception" || line["exception.type"] != nil || line["exception.message"] != nil {
			failed = append(failed, line)
		}
	}

	if len(failed) != 1 {
		return nil, fmt.Errorf("%d lines tell the failure, expected 1: %v", len(failed), failed)
	}

	if failed[0]["event.name"] != "exception" || failed[0]["level"] != "error" ||
		failed[0]["exception.stacktrace"] == nil {
		return nil, fmt.Errorf("the failure is not the event exception, at the level error, with its stack: %v", failed[0])
	}

	return failed[0], nil
}
