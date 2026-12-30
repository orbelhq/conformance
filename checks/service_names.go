package checks

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"time"

	"github.com/orbelhq/conformance/metrics"
	"github.com/orbelhq/conformance/program"
)

const (
	// namedServices is how many called services the metrics of one program can name.
	namedServices = 100
	otherServices = "_OTHER"

	callDuration  = "http_client_request_duration_seconds"
	breakerMetric = "http_client_breaker_open"
)

func serviceNames() []Check {
	return []Check{
		{Says: "names the first 100 services that it calls in its metrics, and counts the next ones together",
			Rules: []string{"O19", "B26"}, Step: 10, Run: onServicesOfManyHosts(namesTheFirstServices)},
		{Says: "names no subscriber of a webhook in its metrics",
			Rules: []string{"O19"}, Step: 10, Run: onPublisherWitness(nil, namesNoSubscriber)},
	}
}

// onServicesOfManyHosts opens two services more than the metrics can name, each one on its own address.
func onServicesOfManyHosts(run func(context.Context, callingServer) error) func(context.Context, Witness) error {
	return func(ctx context.Context, witness Witness) error {
		var opened []*calledService

		defer func() { closeAll(opened) }()

		for number := range namedServices + 2 {
			service, err := startCalledServiceOn(ctx, fmt.Sprintf("127.0.1.%d", 1+number))
			if err != nil {
				return err
			}

			opened = append(opened, service)
		}

		return callingServices(opened, func(hosts ...string) program.Settings {
			settings := privateHosts(hosts...)
			settings["REQUESTS_PER_MINUTE"] = "1000"

			return settings
		}, run)(ctx, witness)
	}
}

func startCalledServiceOn(ctx context.Context, host string) (*calledService, error) {
	listener, err := new(net.ListenConfig).Listen(ctx, "tcp", net.JoinHostPort(host, "0"))
	if err != nil {
		return nil, err
	}

	service := &calledService{statuses: []int{http.StatusOK}}
	service.Server = &httptest.Server{
		Listener: listener, Config: &http.Server{Handler: http.HandlerFunc(service.receive), ReadHeaderTimeout: time.Minute},
	}
	service.Start()

	return service, nil
}

func namesTheFirstServices(ctx context.Context, server callingServer) error {
	call := func(service *calledService) error {
		return server.ask(ctx, service, serviceCall{method: http.MethodPost}).Is(http.StatusOK)
	}

	for _, service := range server.services {
		if err := call(service); err != nil {
			return err
		}
	}

	first, unnamed := server.services[0], server.services[namedServices:]

	// The success of one service hides nothing of the pause of the other.
	err := errors.Join(
		server.breakDown(ctx, unnamed[1], http.StatusInternalServerError), call(unnamed[0]), call(first),
	)
	page, readErr := metrics.Read(ctx, server.process.Metrics)

	return errors.Join(
		err, readErr, namesEach(page, server.services[1:namedServices]),
		page.Is(2, callDuration+"_count", callsTo(first.host(), "200")),
		page.Is(3, callDuration+"_count", callsTo(otherServices, "200")),
		page.Is(failuresBeforePause, callDuration+"_count", callsTo(otherServices, "500")),
		page.HidesFromLabels(unnamed[0].host(), unnamed[1].host()), pausesAnUnnamedService(page),
	)
}

func (s *calledService) host() string {
	return netip.MustParseAddrPort(s.Listener.Addr().String()).Addr().String()
}

func callsTo(service, status string) metrics.Labels {
	return metrics.Labels{"server_address": service, "http_response_status_code": status}
}

func namesEach(page metrics.Page, services []*calledService) error {
	var failures []error
	for _, service := range services {
		failures = append(failures, page.Is(1, callDuration+"_count", callsTo(service.host(), "200")))
	}

	return errors.Join(failures...)
}

func pausesAnUnnamedService(page metrics.Page) error {
	found := page.All(breakerMetric, metrics.Labels{"server_address": otherServices})
	if len(found) != 1 || found[0].Value != 1 {
		return fmt.Errorf("a service without a name is paused, and %s says %v, expected one 1", breakerMetric, found)
	}

	return nil
}

func namesNoSubscriber(ctx context.Context, publisher webhookPublisher, receiver *webhookReceiver) error {
	if err := errors.Join(
		publisher.subscribeAll(ctx, receiver, "/subscriber"), publisher.announce(ctx, "Hello").Is(http.StatusNoContent),
	); err != nil {
		return err
	}

	return publisher.project.whileRuns(ctx, program.Work, func(worker *program.Server) error {
		_, err := receiver.waitFor(ctx, "/subscriber", 1)

		return errors.Join(err, askUntilRight(ctx, func() error { return countsOneUnnamedCall(ctx, worker) }))
	})
}

func countsOneUnnamedCall(ctx context.Context, worker *program.Server) error {
	page, err := metrics.Read(ctx, worker.Metrics)
	if err != nil {
		return err
	}

	calls := page.All(callDuration+"_count", nil)
	if len(calls) != 1 || calls[0].Value != 1 || calls[0].Labels["server_address"] != otherServices {
		return fmt.Errorf("the calls are %v, expected one to %s", calls, otherServices)
	}

	if len(page.All(breakerMetric, metrics.Labels{"server_address": localHost})) > 0 {
		return fmt.Errorf("%s names the subscriber", breakerMetric)
	}

	return nil
}
