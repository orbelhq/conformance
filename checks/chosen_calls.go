package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/orbelhq/conformance/program"
)

const serviceMethods = "GET HEAD POST PUT PATCH DELETE"

func callsToServices() []Check {
	return []Check{
		{Says: "calls a service with the method, the headers and the body that the project chose",
			Rules: []string{"B45"}, Step: 10, Run: onCallingServer(1, sendsWhatWasChosen)},
		{Says: "refuses a call that has a header of the core, a value on two lines, or a body that cannot be",
			Rules: []string{"B45"}, Step: 10, Run: onCallingServer(1, refusesImpossibleCalls)},
		{Says: "shows no value of the headers of a call in its logs, its traces and its metrics",
			Rules: []string{"B46"}, Step: 10, Run: hidesTheHeadersOfCalls},
		{Says: "reads the answer of a service field by field, and believes none that is wrong",
			Rules: []string{"B43"}, Step: 10, Run: onCallingServer(1, readsAnswersByField)},
		{Says: "reads the decimal numbers of a service digit by digit",
			Rules: []string{"B43"}, Step: 10, Run: onCallingServer(1, readsDecimalsOfAService)},
		{Says: "reads a list of a service whatever its length",
			Rules: []string{"B43"}, Step: 10, Run: onCallingServer(1, readsLongListsOfAService)},
		{Says: "answers 503 when a service did nothing, and 500 when nobody knows what it did",
			Rules: []string{"H25"}, Step: 10, Run: onCallingServer(15, translatesTheRefusalsOfAService)},
		{Says: "reads 1 MB at most of the answer to a call during a request",
			Rules: []string{"P5"}, Step: 10, Run: onCallingServer(2, limitsTheSizeOfAnswers)},
	}
}

func sendsWhatWasChosen(ctx context.Context, server callingServer) error {
	service := server.services[0].willAnswerStatuses(http.StatusCreated).willAnswerBody("done")
	headers := map[string]string{"Api-Version": "2026-01", "Authorization": "Bearer key"}

	asked := []serviceCall{
		{method: http.MethodPost, body: "json"}, {method: http.MethodPost, body: "form"},
		{method: http.MethodPost, body: "file"}, {method: http.MethodPost, body: "text"},
		{method: http.MethodPut, body: "json"}, {method: http.MethodDelete, body: "json"},
	}
	for method := range strings.FieldsSeq(serviceMethods) {
		asked = append(asked, serviceCall{method: method})
	}

	var failures []error

	for _, call := range asked {
		call.headers = headers
		expected := callView{http.StatusCreated, "done"}

		if call.method == http.MethodHead {
			expected.Body = ""
		}

		answer := server.ask(ctx, service, call)
		failures = append(failures, expected.isIn(answer), service.receivedLast(call))
	}

	return errors.Join(failures...)
}

func (s *calledService) receivedLast(expected serviceCall) error {
	calls := s.calls()
	if len(calls) == 0 {
		return errors.New("the service received no call")
	}

	last := calls[len(calls)-1]
	if last.method != expected.method || last.content != contentOf(expected.body) {
		return fmt.Errorf(
			"the service received %s with %+v, expected %s with %+v",
			last.method, last.content, expected.method, contentOf(expected.body),
		)
	}

	for name, value := range expected.headers {
		if last.headers.Get(name) != value {
			return fmt.Errorf("the service received %s: %q, expected %q", name, last.headers.Get(name), value)
		}
	}

	return nil
}

func refusesImpossibleCalls(ctx context.Context, server callingServer) error {
	refused := map[string]serviceCall{
		"two bodies":       {method: http.MethodPost, body: "json_and_form"},
		"a body with GET":  {method: http.MethodGet, body: "json"},
		"a body with HEAD": {method: http.MethodHead, body: "json"},
	}

	return errors.Join(
		checkEach(refused, func(call serviceCall) error {
			return isInternalError(server.ask(ctx, server.services[0], call))
		}),
		checkEach(map[string]string{
			"two lines": "1\r\nX-Other: 2", "a line feed": "1\nX-Other: 2", "a carriage return": "1\rX-Other: 2",
		}, func(value string) error { return server.refusesHeader(ctx, "Api-Version", value) }),
		server.refusesTheHeadersOfTheCore(ctx),
		server.services[0].receivedExactly(0),
	)
}

func (s callingServer) refusesTheHeadersOfTheCore(ctx context.Context) error {
	var failures []error

	for _, name := range []string{
		"Host", "Content-Length", "Transfer-Encoding", "Connection", "traceparent", "tracestate",
	} {
		for _, written := range []string{name, strings.ToUpper(name)} {
			failures = append(failures, s.refusesHeader(ctx, written, "1"))
		}
	}

	return errors.Join(failures...)
}

// refusesHeader wants the name of the header in the logs: the project must know what to correct.
func (s callingServer) refusesHeader(ctx context.Context, name, value string) error {
	answer := s.ask(ctx, s.services[0], serviceCall{
		method: http.MethodPost, headers: map[string]string{name: value},
	})
	if err := isInternalError(answer); err != nil {
		return fmt.Errorf("the header %s: %w", name, err)
	}

	lines, err := s.process.Output.WaitForRequestLines(ctx, answer.RequestID)
	if err != nil {
		return err
	}

	isNamed := func(line program.Line) bool {
		message := strings.ToLower(fmt.Sprint(line["exception.message"]))

		return strings.Contains(message, strings.ToLower(name))
	}
	if !slices.ContainsFunc(lines, isNamed) {
		return fmt.Errorf("no exception.message names the header %s, which was refused", name)
	}

	return nil
}
