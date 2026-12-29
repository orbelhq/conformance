package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"

	"github.com/orbelhq/conformance/api"
)

const (
	givenTrace    = "4bf92f3577b34da6a3ce929d0e0e4736"
	givenSpan     = "00f067aa0ba902b7"
	callersAtOnce = 20
	letters       = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789._-"
)

func tracing() []Check {
	return []Check{
		{Says: "keeps a right X-Request-Id, and gives it back on every answer",
			Rules: []string{"O9"}, Step: 3, Run: keepsTheRequestID},
		{Says: "replaces an X-Request-Id that could harm the logs",
			Rules: []string{"O9"}, Step: 3, Run: replacesAWrongRequestID},
		{Says: "continues a right traceparent", Rules: []string{"O10"}, Step: 3, Run: continuesATrace},
		{Says: "replaces a wrong traceparent", Rules: []string{"O10"}, Step: 3, Run: replacesAWrongTrace},
		{Says: "never mixes two requests at the same time", Rules: []string{"O11"}, Step: 3, Run: keepsRequestsApart},
	}
}

func getWithRequestID(ctx context.Context, witness Witness, path, id string) api.Answer {
	return witness.API().
		Send(ctx, api.Request{Method: http.MethodGet, Path: path, Headers: map[string]string{"X-Request-Id": id}})
}

func keepsTheRequestID(ctx context.Context, witness Witness) error {
	for number, path := range []string{countries + "FR", unknownPlace, countries + "france", unwritable} {
		id := fmt.Sprintf("Order_12.%d-%s", number, strings.Repeat("x", 53))

		if err := getWithRequestID(ctx, witness, path, id).CheckHeader("X-Request-Id", id); err != nil {
			return err
		}
	}

	return getWithRequestID(ctx, witness, countries+"FR", "7").CheckHeader("X-Request-Id", "7")
}

func replacesAWrongRequestID(ctx context.Context, witness Witness) error {
	return checkEach(map[string]string{
		"65 characters": strings.Repeat("x", 65),
		"space":         "a b",
		"quote":         `a"b`,
		"accent":        "é",
		"brace":         "{a}",
	}, func(id string) error {
		answer := getWithRequestID(ctx, witness, countries+"FR", id)
		if answer.Failure() != nil {
			return answer.Failure()
		}

		given := answer.Headers.Get("X-Request-Id")
		if given == "" || given == id || strings.Trim(given, letters) != "" {
			return answer.Wrong("X-Request-Id is %q", given)
		}

		return nil
	})
}

func getWithTraceparent(ctx context.Context, witness Witness, parent string) (string, string, error) {
	answer := witness.API().Send(ctx, api.Request{
		Method: http.MethodGet, Path: countries + "FR", Headers: map[string]string{"traceparent": parent},
	})

	line, err := requestLine(ctx, witness, answer)
	if err != nil {
		return "", "", err
	}

	return fmt.Sprint(line["trace_id"]), fmt.Sprint(line["span_id"]), isTraced(line)
}

func continuesATrace(ctx context.Context, witness Witness) error {
	for _, flags := range []string{"00", "01"} {
		trace, span, err := getWithTraceparent(ctx, witness, "00-"+givenTrace+"-"+givenSpan+"-"+flags)
		if err != nil {
			return err
		}

		if trace != givenTrace || span == givenSpan {
			return fmt.Errorf("trace_id is %s and span_id is %s, expected the same trace and a new span", trace, span)
		}
	}

	return nil
}

func replacesAWrongTrace(ctx context.Context, witness Witness) error {
	return checkEach(map[string]string{
		"trace of zeros":    "00-" + strings.Repeat("0", 32) + "-" + givenSpan + "-01",
		"span of zeros":     "00-" + givenTrace + "-" + strings.Repeat("0", 16) + "-01",
		"capital letters":   "00-" + strings.ToUpper(givenTrace) + "-" + givenSpan + "-01",
		"forbidden version": "ff-" + givenTrace + "-" + givenSpan + "-01",
		"short trace":       "00-" + givenTrace[:31] + "-" + givenSpan + "-01",
		"no flags":          "00-" + givenTrace + "-" + givenSpan,
		"more after it":     "00-" + givenTrace + "-" + givenSpan + "-01-more",
	}, func(parent string) error {
		trace, _, err := getWithTraceparent(ctx, witness, parent)
		if err != nil {
			return err
		}

		if strings.EqualFold(trace, givenTrace) || strings.HasPrefix(trace, givenTrace[:31]) {
			return errors.New("the wrong trace is continued")
		}

		return nil
	})
}

// keepsRequestsApart gives each request its own country, and looks for it in the line of the request.
func keepsRequestsApart(ctx context.Context, witness Witness) error {
	failures := make([]error, callersAtOnce)

	var all sync.WaitGroup

	for caller := range callersAtOnce {
		all.Go(func() { failures[caller] = findsItsOwnCountryInTheLogs(ctx, witness, letters[caller:caller+1]) })
	}

	all.Wait()

	return errors.Join(failures...)
}

func findsItsOwnCountryInTheLogs(ctx context.Context, witness Witness, first string) error {
	for second := 'A'; second <= 'J'; second++ {
		path := countries + first + string(second)

		line, err := requestLine(ctx, witness, witness.API().Get(ctx, path))
		if err != nil {
			return err
		}

		if line["url.path"] != path {
			return fmt.Errorf("the line of %s says %v", path, line["url.path"])
		}
	}

	return nil
}
