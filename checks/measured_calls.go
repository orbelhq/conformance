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
	service, other := server.services[0], server.services[1]

	answered := errors.Join(
		server.ask(ctx, service, serviceCall{method: http.MethodPost}).Is(http.StatusOK),
		server.ask(ctx, other, serviceCall{method: http.MethodPost}).Is(http.StatusOK),
	)

	before, err := metrics.Read(ctx, server.process.Metrics)
	if err = errors.Join(
		answered, err, before.Is(0, breakerMetric, service.breakerLabels()),
		server.breakDown(ctx, service, http.StatusInternalServerError),
	); err != nil {
		return err
	}

	after, err := metrics.Read(ctx, server.process.Metrics)

	return errors.Join(
		err, countsTheCalls(after),
		after.Is(1, breakerMetric, service.breakerLabels()), after.Is(0, breakerMetric, other.breakerLabels()),
		after.HasOnlyLabels(breakerMetric, "server_address", "server_port"),
	)
}

func (s *calledService) breakerLabels() metrics.Labels {
	address := netip.MustParseAddrPort(s.Listener.Addr().String())

	return metrics.Labels{"server_address": address.Addr().String(), "server_port": strconv.Itoa(int(address.Port()))}
}

func countsTheCalls(page metrics.Page) error {
	return errors.Join(
		page.Is(2, callDuration+"_count", callsTo(localHost, "200")),
		page.Is(failuresBeforePause, callDuration+"_count", callsTo(localHost, "500")),
		hasRequestBuckets(page, callDuration, callsTo(localHost, "200")),
		page.HasOnlyLabels(callDuration+"_count", "server_address", "http_response_status_code"),
	)
}
