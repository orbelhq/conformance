package checks

import (
	"context"
	"errors"
	"net/http"

	"github.com/orbelhq/conformance/metrics"
)

// measuresTheCalls finds a service by its host: OpenTelemetry writes no port in `server.address`.
func measuresTheCalls(ctx context.Context, server callingServer) error {
	service, host := server.services[0], metrics.Labels{"server_address": "127.0.0.1"}

	answered := server.ask(ctx, service, serviceCall{method: http.MethodPost}).Is(http.StatusOK)

	before, err := metrics.Read(ctx, server.process.Metrics)
	if err = errors.Join(answered, err, server.breakDown(ctx, service, http.StatusInternalServerError)); err != nil {
		return err
	}

	after, err := metrics.Read(ctx, server.process.Metrics)
	calls := func(status string) error {
		return after.Is(map[string]float64{"200": 1, "500": failuresBeforePause}[status],
			"http_client_request_duration_seconds_count",
			metrics.Labels{"server_address": "127.0.0.1", "http_response_status_code": status})
	}

	var limits []string
	for _, bucket := range after.All("http_client_request_duration_seconds_bucket", metrics.Labels{
		"server_address": "127.0.0.1", "http_response_status_code": "200",
	}) {
		limits = append(limits, bucket.Labels["le"])
	}

	if len(before.All("orbel_http_client_breaker_open", host)) > 0 {
		err = errors.Join(err, before.Is(0, "orbel_http_client_breaker_open", host))
	}

	return errors.Join(
		err, calls("200"), calls("500"), hasRequestBuckets(limits), after.Is(1, "orbel_http_client_breaker_open", host),
		after.HasOnlyLabels("orbel_http_client_breaker_open", "server_address"),
		after.HasOnlyLabels("http_client_request_duration_seconds_count", "server_address", "http_response_status_code"),
	)
}
