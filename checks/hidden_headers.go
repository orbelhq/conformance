package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/metrics"
)

func hidesTheHeadersOfCalls(ctx context.Context, witness Witness) error {
	collector := startTraceCollector()
	defer collector.server.Close()

	return onCallingServerWith(collector.settings, 2, func(ctx context.Context, server callingServer) error {
		answered, err := server.callWithSecrets(ctx)

		return errors.Join(
			err, server.showsNoSecret(ctx),
			collector.waitForTrace(ctx, server.process, answered, func(sent trace) error {
				if sent.count(isOutgoingCall) == 0 {
					return errors.New("the trace does not show the call")
				}

				return nil
			}),
			hasNothingPrivate(collector.Text()),
		)
	})(ctx, witness)
}

// callWithSecrets calls a service that answers and one that refuses, then gives a header that the core refuses. It
// returns the answer of the first call.
func (s callingServer) callWithSecrets(ctx context.Context) (api.Answer, error) {
	secret := serviceCall{method: http.MethodPost, headers: map[string]string{
		"Authorization": "Bearer zebra", "Api-Version": "version-zebra",
	}}
	forbidden := serviceCall{method: http.MethodPost, headers: map[string]string{"tracestate": "state-zebra"}}
	refusing := s.services[1].willAnswerStatuses(http.StatusBadRequest)

	answered := s.ask(ctx, s.services[0], secret)
	refused, impossible := s.ask(ctx, refusing, secret), s.ask(ctx, refusing, forbidden)
	failures := []error{answered.Is(http.StatusOK), isInternalError(refused), isInternalError(impossible)}

	for _, answer := range []api.Answer{answered, refused, impossible} {
		lines, err := s.process.Output.WaitForRequestLines(ctx, answer.RequestID)
		failures = append(failures, err, holdsNoSecret(lines))
	}

	return answered, errors.Join(failures...)
}

func (s callingServer) showsNoSecret(ctx context.Context) error {
	page, err := metrics.Read(ctx, s.process.Metrics)
	if strings.Contains(fmt.Sprint(page), "zebra") {
		err = errors.New("a metric shows a header")
	}

	if strings.Contains(s.process.Output.Errors(), "zebra") {
		err = errors.Join(err, errors.New("a header is in the error output"))
	}

	return err
}
