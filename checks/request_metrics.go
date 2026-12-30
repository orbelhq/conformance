package checks

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/metrics"
	"github.com/orbelhq/conformance/program"
)

const (
	requestDuration = "http_server_request_duration_seconds"
	// countryRoute is an address as the project writes it.
	countryRoute = "/v1/countries/{countryCode}"
)

func requestMetrics() []Check {
	return []Check{
		{Says: "counts each request once, and shows the same numbers whichever of its processes answers",
			Rules: []string{"O18", "O20"}, Step: 9, Run: onNewSQLiteServer(nil, countsEachRequest)},
		{Says: "measures how long its requests take, with the buckets of OpenTelemetry",
			Rules: []string{"O18"}, Step: 9, Run: onNewSQLiteServer(nil, measuresHowLongRequestsTake)},
		{Says: "gives to its metrics the labels of the rules, and no other",
			Rules: []string{"O18", "O19"}, Step: 9, Run: onNewSQLiteServer(nil, hasLabelsOfTheRules)},
		{Says: "never writes what a caller sends in the labels of its metrics",
			Rules: []string{"O19"}, Step: 9, Run: onNewSQLiteServer(nil, hidesCallersFromLabels)},
	}
}

func countsEachRequest(ctx context.Context, server *program.Server) error {
	const requests, readings = 300, 40

	client := api.Client{Address: server.Address}

	for range requests / 30 {
		found := atOnce(20, func() api.Answer { return client.Get(ctx, countries+"FR") })
		missing := atOnce(10, func() api.Answer { return client.Get(ctx, countries+"ZZ") })

		_, err := countOf(missing, http.StatusNotFound)
		if err = errors.Join(err, allAnswered(found)); err != nil {
			return err
		}
	}

	isRight := func() error {
		page, err := metrics.Read(ctx, server.Metrics)

		return errors.Join(
			err,
			countsRequests(page, requests*2/3, http.StatusOK),
			countsRequests(page, requests/3, http.StatusNotFound),
		)
	}

	if err := askUntilRight(ctx, isRight); err != nil {
		return err
	}

	for range readings {
		if err := isRight(); err != nil {
			return fmt.Errorf("another reading gives other numbers: %w", err)
		}
	}

	return nil
}

func countsRequests(page metrics.Page, expected float64, status int) error {
	return page.Is(expected, requestDuration+"_count", metrics.Labels{
		"http_request_method":       http.MethodGet,
		"http_route":                countryRoute,
		"http_response_status_code": strconv.Itoa(status),
	})
}

// measuresHowLongRequestsTake asks for an answer that takes one second.
func measuresHowLongRequestsTake(ctx context.Context, server *program.Server) error {
	if err := (api.Client{Address: server.Address}).Get(ctx, "/v1/pauses/1").Is(http.StatusOK); err != nil {
		return err
	}

	return askUntilRight(ctx, func() error {
		page, err := metrics.Read(ctx, server.Metrics)
		if err != nil {
			return err
		}

		return hasOnePauseOfOneSecond(page)
	})
}

// hasOnePauseOfOneSecond leaves out the bucket of one second itself: a timer can end a little early.
func hasOnePauseOfOneSecond(page metrics.Page) error {
	pauses := metrics.Labels{"http_route": "/v1/pauses/{seconds}"}

	failures := []error{page.Is(1, requestDuration+"_count", pauses)}

	seconds, err := page.Value(requestDuration+"_sum", pauses)
	if err == nil && (seconds < 0.9 || seconds > 2.5) {
		err = fmt.Errorf("a pause of one second is measured as %g s", seconds)
	}

	var limits []string

	for _, bucket := range page.All(requestDuration+"_bucket", pauses) {
		limits = append(limits, bucket.Labels["le"])

		limit, wrong := strconv.ParseFloat(bucket.Labels["le"], 64)
		if wrong != nil || (limit <= 0.75 && bucket.Value != 0) || (limit >= 2.5 && bucket.Value != 1) {
			failures = append(failures, fmt.Errorf("a pause of one second gives the bucket %v", bucket))
		}
	}

	return errors.Join(append(failures, err, hasRequestBuckets(limits))...)
}

// hasRequestBuckets wants the smallest one first: the format of Prometheus asks for it.
func hasRequestBuckets(limits []string) error {
	expected := []float64{0.005, 0.01, 0.025, 0.05, 0.075, 0.1, 0.25, 0.5, 0.75, 1, 2.5, 5, 7.5, 10, math.Inf(1)}

	var found []float64

	for _, text := range limits {
		limit, err := strconv.ParseFloat(text, 64)
		if err != nil {
			return err
		}

		found = append(found, limit)
	}

	if !slices.Equal(found, expected) {
		return fmt.Errorf("the buckets are %q, expected %v", strings.Join(limits, " "), expected)
	}

	return nil
}
