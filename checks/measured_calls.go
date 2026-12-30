package checks

import (
	"context"
	"errors"
	"net/http"
	"net/netip"
	"strconv"

	"github.com/orbelhq/conformance/metrics"
)

// measuresTheCalls finds the durations by the host alone, and a service that is paused by its port too.
func measuresTheCalls(ctx context.Context, server callingServer) error {
	const breaker = "http_client_breaker_open"

	service, other := server.services[0], server.services[1]

	answered := errors.Join(
		server.ask(ctx, service, serviceCall{method: http.MethodPost}).Is(http.StatusOK),
		server.ask(ctx, other, serviceCall{method: http.MethodPost}).Is(http.StatusOK),
	)

	before, err := metrics.Read(ctx, server.process.Metrics)
	if err = errors.Join(
		answered, err, before.Is(0, breaker, service.breakerLabels()),
		server.breakDown(ctx, service, http.StatusInternalServerError),
	); err != nil {
		return err
	}

	after, err := metrics.Read(ctx, server.process.Metrics)

	return errors.Join(
		err, countsTheCalls(after),
		after.Is(1, breaker, service.breakerLabels()), after.Is(0, breaker, other.breakerLabels()),
		after.HasOnlyLabels(breaker, "server_address", "server_port"),
	)
}

func (s *calledService) breakerLabels() metrics.Labels {
	address := netip.MustParseAddrPort(s.Listener.Addr().String())

	return metrics.Labels{"server_address": address.Addr().String(), "server_port": strconv.Itoa(int(address.Port()))}
}

func countsTheCalls(page metrics.Page) error {
	const duration = "http_client_request_duration_seconds"

	calls := func(status string) metrics.Labels {
		return metrics.Labels{"server_address": localHost, "http_response_status_code": status}
	}

	return errors.Join(
		page.Is(2, duration+"_count", calls("200")), page.Is(failuresBeforePause, duration+"_count", calls("500")),
		hasRequestBuckets(page, duration, calls("200")),
		page.HasOnlyLabels(duration+"_count", "server_address", "http_response_status_code"),
	)
}
