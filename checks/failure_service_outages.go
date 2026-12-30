package checks

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

// ignoresASilentFailureService keeps every connection open, without an answer, until the core leaves.
func ignoresASilentFailureService(ctx context.Context, witness Witness) error {
	var arrived, left atomic.Int64

	silent := http.HandlerFunc(func(_ http.ResponseWriter, request *http.Request) {
		arrived.Add(1)

		// Until the whole body is read, nothing says that the caller left.
		if _, err := io.Copy(io.Discard, request.Body); err == nil {
			<-request.Context().Done()
		}

		left.Add(1)
	})

	return onServerReportingTo(silent, func(ctx context.Context, server *program.Server) error {
		client := api.Client{Address: server.Address}

		if err := answersFastDuringFailures(ctx, client); err != nil {
			return err
		}

		if err := askUntilRight(ctx, func() error {
			if left.Load() == 0 {
				return fmt.Errorf("%d reports arrived, and the core still waits for an answer to each", arrived.Load())
			}

			return nil
		}); err != nil {
			return err
		}

		last := client.Post(ctx, failures, `{"text":"hello"}`)

		return errors.Join(
			last.Is(http.StatusInternalServerError), server.AskToStop(), endsBackgroundWork(ctx, server, last),
		)
	})(ctx, witness)
}

func ignoresABrokenFailureService(ctx context.Context, witness Witness) error {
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
	}, func(broken http.HandlerFunc) error {
		return onServerReportingTo(broken, func(ctx context.Context, server *program.Server) error {
			return answersFastDuringFailures(ctx, api.Client{Address: server.Address})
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
		return fmt.Errorf("%d rounds of 21 answers took %s while the service of the failures is broken", rounds, waited)
	}

	return nil
}
