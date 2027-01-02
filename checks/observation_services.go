package checks

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
	"github.com/orbelhq/conformance/sentry"
)

func observationServices() []Check {
	return []Check{
		{Says: "refuses to start with a wrong SENTRY_DSN or OTEL_EXPORTER_OTLP_ENDPOINT",
			Rules: []string{"P2", "O15"}, Step: 9,
			Run: refusesEachWith(misplacedValue, "SENTRY_DSN", "OTEL_EXPORTER_OTLP_ENDPOINT")},
		{Says: "refuses to start when SENTRY_DSN or OTEL_EXPORTER_OTLP_ENDPOINT is a private address that nobody allowed",
			Rules: []string{"P2", "P16"}, Step: 9, Run: refusesPrivateServices},
		{Says: "sends its last failure to SENTRY_DSN before it ends",
			Rules: []string{"P11", "O23"}, Step: 9, Run: onReportingServer(onDeveloperMachine(), sendsItsLastFailure)},
		{Says: "sends its last trace before it ends",
			Rules: []string{"P11", "O22"}, Step: 9, Run: onTracedServer(onDeveloperMachine(), sendsItsLastTrace)},
		{Says: "answers as fast, and stops as well, while the two services of observation are silent, and writes it",
			Rules: []string{"O25", "P11"}, Step: 9, Run: ignoresASilentService},
		{Says: "answers as fast when SENTRY_DSN and OTEL_EXPORTER_OTLP_ENDPOINT cut or refuse, and writes that they fail",
			Rules: []string{"O25", "O6"}, Step: 9, Run: ignoresABrokenService},
	}
}

// refusesPrivateServices also tries https: a core that only refuses to send in clear is not enough. Each address holds
// what no refusal may show.
func refusesPrivateServices(ctx context.Context, witness Witness) error {
	const reports, traces = "SENTRY_DSN", "OTEL_EXPORTER_OTLP_ENDPOINT"

	cases := map[string]startRefusal{}

	for _, host := range []string{"127.0.0.1:4000", "localhost:4000", "[::1]:4000", "10.0.0.7:4000", "169.254.169.254"} {
		for _, scheme := range []string{"http://", "https://"} {
			dsn := strings.NewReplacer("http://", scheme, sentry.PublicKey, misplacedNumber).Replace(sentry.DSN(host))
			endpoint := scheme + host + "/" + misplacedValue

			cases[reports+"="+dsn] = startRefusal{
				program.Settings{reports: dsn}, []string{reports, "ALLOWED_PRIVATE_HOSTS"},
			}
			cases[traces+"="+endpoint] = startRefusal{
				program.Settings{traces: endpoint}, []string{traces, "ALLOWED_PRIVATE_HOSTS"},
			}
		}
	}

	return checkEach(cases, func(refusal startRefusal) error { return refusal.check(ctx, witness) })
}

// onDeveloperMachine makes the core end without waiting 5 seconds first, and show the messages that nobody carries.
func onDeveloperMachine() program.Settings {
	return program.Settings{"ENVIRONMENT": "local"}
}

// faultyService counts what arrives, and how many of these requests ended.
type faultyService struct {
	name           string
	answer         http.HandlerFunc
	arrived, ended atomic.Int64
}

func (s *faultyService) ServeHTTP(answer http.ResponseWriter, request *http.Request) {
	s.arrived.Add(1)
	s.answer(answer, request)
	s.ended.Add(1)
}

func (s *faultyService) sawAnEnd() error {
	if s.ended.Load() == 0 {
		return fmt.Errorf("%s received %d requests, and none of them ended", s.name, s.arrived.Load())
	}

	return nil
}

// duringFaults gives a check a server that sends its failures and its traces to two services that answer like this.
// The core must give up on each of them.
func duringFaults(
	answer http.HandlerFunc, run func(context.Context, *program.Server) error,
) func(context.Context, Witness) error {
	return func(ctx context.Context, witness Witness) error {
		failures := &faultyService{name: "SENTRY_DSN", answer: answer}
		traces := &faultyService{name: "OTEL_EXPORTER_OTLP_ENDPOINT", answer: answer}

		failureServer, traceServer := httptest.NewServer(failures), httptest.NewServer(traces)
		defer failureServer.Close()
		defer traceServer.Close()

		hosts := []string{failureServer.Listener.Addr().String(), traceServer.Listener.Addr().String()}

		return onNewSQLiteServer(program.Settings{
			"SENTRY_DSN": sentry.DSN(hosts[0]), "OTEL_EXPORTER_OTLP_ENDPOINT": traceServer.URL,
			"ALLOWED_PRIVATE_HOSTS": strings.Join(hosts, ","),
		}, func(ctx context.Context, server *program.Server) error {
			if err := answersFastDuringFailures(ctx, api.Client{Address: server.Address}); err != nil {
				return err
			}

			if err := askUntilRight(ctx, func() error {
				return errors.Join(failures.sawAnEnd(), traces.sawAnEnd())
			}); err != nil {
				return err
			}

			return run(ctx, server)
		})(ctx, witness)
	}
}

// ignoresASilentService keeps every connection open, without an answer, until the core leaves.
func ignoresASilentService(ctx context.Context, witness Witness) error {
	return duringFaults(func(_ http.ResponseWriter, request *http.Request) {
		// Until the whole body is read, nothing says that the caller left.
		if _, err := io.Copy(io.Discard, request.Body); err == nil {
			<-request.Context().Done()
		}
	}, func(ctx context.Context, server *program.Server) error {
		if err := saysThatServicesFail(ctx, server); err != nil {
			return err
		}

		last := api.Client{Address: server.Address}.Post(ctx, failures, `{"text":"hello"}`)

		return errors.Join(
			last.Is(http.StatusInternalServerError), server.AskToStop(), endsBackgroundWork(ctx, server, last),
		)
	})(ctx, witness)
}

func ignoresABrokenService(ctx context.Context, witness Witness) error {
	return checkEach(map[string]http.HandlerFunc{
		"refuses": func(answer http.ResponseWriter, _ *http.Request) {
			answer.WriteHeader(http.StatusServiceUnavailable)
		},
		"cuts": func(answer http.ResponseWriter, _ *http.Request) {
			connection, _, err := http.NewResponseController(answer).Hijack()
			if err != nil || connection.Close() != nil {
				answer.WriteHeader(http.StatusBadGateway)
			}
		},
	}, func(answer http.HandlerFunc) error {
		return duringFaults(answer, func(ctx context.Context, server *program.Server) error {
			return errors.Join(isReady(ctx, api.Client{Address: server.Address}), saysThatServicesFail(ctx, server))
		})(ctx, witness)
	})
}

// answersFastDuringFailures measures all the rounds together: one that is slow by chance changes nothing, and a core
// that waits for the service even one second each time goes over.
func answersFastDuringFailures(ctx context.Context, client api.Client) error {
	const (
		rounds = 15
		most   = 8 * time.Second
	)

	asked := time.Now()

	for range rounds {
		broken := atOnce(20, func() api.Answer { return client.Post(ctx, failures, `{"text":"hello"}`) })
		right := client.Get(ctx, countries+"FR")

		_, err := countOf(broken, http.StatusInternalServerError)
		if err = errors.Join(err, right.Is(http.StatusOK)); err != nil {
			return err
		}
	}

	if waited := time.Since(asked); waited > most {
		return fmt.Errorf("%d rounds of 21 answers took %s while the services are broken", rounds, waited)
	}

	return nil
}
