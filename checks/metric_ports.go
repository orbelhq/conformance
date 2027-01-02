package checks

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/metrics"
	"github.com/orbelhq/conformance/program"
)

const (
	localHost = "127.0.0.1"
	// otherLocalHost is this machine too, on Linux: a program that listens on 127.0.0.1 alone does not answer there.
	otherLocalHost = "127.0.0.2"

	defaultMetricsPort       = "9464"
	defaultWorkerMetricsPort = "9465"
)

func metricPorts() []Check {
	return []Check{
		{Says: "shows its metrics to its own machine alone, and never on the port of the API",
			Rules: []string{"O17"}, Step: 9, Run: onNewSQLiteServer(nil, showsMetricsToItsMachineOnly)},
		{Says: "shows its metrics where METRICS_HOST says, and nowhere else, with those of its worker",
			Rules: []string{"O17"}, Step: 9, Run: onWitnessInJobs(onSQLiteProject(showsMetricsOnAnotherHost))},
		{Says: "shows its metrics on the ports 9464 and 9465 without a setting",
			Rules: []string{"O17"}, Step: 9, Run: onWitnessInJobs(onSQLiteProject(showsMetricsOnTheDefaultPorts))},
		{Says: "refuses to start with a wrong METRICS_PORT or METRICS_HOST",
			Rules: []string{"O17", "P2"}, Step: 9, Run: refusesEachWith(misplacedValue, "METRICS_PORT", "METRICS_HOST")},
	}
}

func showsMetricsToItsMachineOnly(ctx context.Context, server *program.Server) error {
	return errors.Join(
		waitForMetrics(ctx, metricsOn(localHost, server)),
		isUnanswered(ctx, metricsOn(otherLocalHost, server)),
		api.Client{Address: server.Address}.Get(ctx, "/metrics").Refuses(http.StatusNotFound),
	)
}

func showsMetricsOnAnotherHost(ctx context.Context, own project) error {
	settings := program.Settings{"METRICS_HOST": otherLocalHost}

	return own.withServer(ctx, settings, func(ctx context.Context, server projectServer) error {
		return server.whileRuns(ctx, program.Work, func(worker *program.Server) error {
			return errors.Join(
				waitForMetrics(ctx, metricsOn(otherLocalHost, server.process)),
				isUnanswered(ctx, metricsOn(localHost, server.process)),
				waitForMetrics(ctx, metricsOn(otherLocalHost, worker)),
				isUnanswered(ctx, metricsOn(localHost, worker)),
			)
		})
	})
}

func metricsOn(host string, server *program.Server) string {
	return host + strings.TrimPrefix(server.Metrics, localHost)
}

func waitForMetrics(ctx context.Context, address string) error {
	return askUntilRight(ctx, func() error {
		_, err := metrics.Read(ctx, address)

		return err
	})
}

func isUnanswered(ctx context.Context, address string) error {
	if answer := (api.Client{Address: address}).Get(ctx, "/metrics"); answer.Failure() == nil {
		return answer.Wrong("%s should be closed", address)
	}

	return nil
}

func showsMetricsOnTheDefaultPorts(ctx context.Context, own project) error {
	apiMetrics := net.JoinHostPort(localHost, defaultMetricsPort)
	workerMetrics := net.JoinHostPort(localHost, defaultWorkerMetricsPort)

	if err := errors.Join(isFree(ctx, apiMetrics), isFree(ctx, workerMetrics)); err != nil {
		return fmt.Errorf("another program of this machine uses a port that this check needs: %w", err)
	}

	withoutPorts := program.Settings{"METRICS_PORT": "", "METRICS_WORKER_PORT": ""}

	return own.withServer(ctx, withoutPorts, func(ctx context.Context, server projectServer) error {
		return server.whileRuns(ctx, program.Work, func(*program.Server) error {
			return errors.Join(waitForMetrics(ctx, apiMetrics), waitForMetrics(ctx, workerMetrics))
		})
	})
}

func isFree(ctx context.Context, address string) error {
	listener, err := new(net.ListenConfig).Listen(ctx, "tcp", address)
	if err != nil {
		return err
	}

	return listener.Close()
}
