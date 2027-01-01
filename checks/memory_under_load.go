package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sync/atomic"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

const (
	// memoryOfServer is the least that a server must live with.
	memoryOfServer = 256 * megabyte
	// bodiesTogether and signInsTogether are the two loads that the rules name.
	bodiesTogether  = 256
	signInsTogether = 64
	// passwordsAtOnce is how many passwords a server hashes at the same time.
	passwordsAtOnce = 4
)

func memoryUnderLoad() []Check {
	return []Check{
		{Says: "survives 256 large bodies at once with 256 MB",
			Rules: []string{"M10", "M3"}, Step: 9, MeasuresMemory: true,
			Run: onNewSQLiteServer(program.Settings{"MEMORY_LIMIT": "256MB"}, survivesLargeBodies)},
		{Says: "survives 256 JSON bodies at once with 256 MB, each with 50,000 values",
			Rules: []string{"M10", "M3"}, Step: 9, MeasuresMemory: true,
			Run: onNewSQLiteServer(program.Settings{"MEMORY_LIMIT": "256MB"}, survivesManyValues)},
		{Says: "survives 64 sign ins at once with 256 MB",
			Rules: []string{"M10", "M3"}, Step: 9, MeasuresMemory: true,
			Run: onAccountServer(
				program.Settings{"MEMORY_LIMIT": "256MB", "TRUSTED_PROXIES": "127.0.0.1"}, withMember(survivesSignIns),
			)},
	}
}

// survivesLargeBodies accepts a request without an answer: a core may refuse a body before it has read it all.
func survivesLargeBodies(ctx context.Context, server *program.Server) error {
	client := api.Client{Address: server.Address}
	body := padded(`{"seconds":1}`, megabyte)

	answers, err := askUnderMemoryLimit(server, bodiesTogether, func() api.Answer {
		return client.Post(ctx, sentPauses, body)
	})
	answers = slices.DeleteFunc(answers, func(answer api.Answer) bool { return answer.Failure() != nil })

	return errors.Join(
		err,
		haveStatusOrAreBusy(answers, http.StatusNoContent, largeBodiesAtOnce),
		sendLargeBody(ctx, client, 0).Is(http.StatusNoContent),
		// A server that reads no body takes no memory either.
		client.Post(ctx, sentPauses, padded("{}", largestUsualBody+1)).Blames("seconds: required"),
	)
}

// survivesManyValues sends small objects: each one takes far more memory than its text.
func survivesManyValues(ctx context.Context, server *program.Server) error {
	client := api.Client{Address: server.Address}
	values := jsonList(`{"text":"a short text"}`, (mostValues-3)/2)

	answers, err := askUnderMemoryLimit(server, bodiesTogether, func() api.Answer {
		return sendUnknownList(ctx, client, sentPauses, values)
	})
	answers = slices.DeleteFunc(answers, func(answer api.Answer) bool { return answer.Failure() != nil })

	return errors.Join(
		err,
		haveStatusOrAreBusy(answers, http.StatusUnprocessableEntity, largeBodiesAtOnce),
		sendLargeBody(ctx, client, 0).Is(http.StatusNoContent),
	)
}

func survivesSignIns(ctx context.Context, server accountServer, member user) error {
	var addresses atomic.Int64

	answers, err := askUnderMemoryLimit(server.process, signInsTogether, func() api.Answer {
		// Each one comes from its own address, under the limit of sign ins.
		return member.signInFrom(ctx, fmt.Sprintf("203.0.113.%d", addresses.Add(1)))
	})

	return errors.Join(
		err, haveStatusOrAreBusy(answers, http.StatusCreated, passwordsAtOnce), member.isSignedIn(ctx),
	)
}

// haveStatusOrAreBusy also refuses fewer answers with this status than the least.
func haveStatusOrAreBusy(answers []api.Answer, status, least int) error {
	var failures []error

	found := 0

	for _, answer := range answers {
		if answer.Is(status) == nil {
			found++

			continue
		}

		failures = append(failures, isBusy(answer))
	}

	if found < least {
		failures = append(failures, fmt.Errorf("%d answers have the status %d, expected %d or more", found, status, least))
	}

	return errors.Join(failures...)
}

// askUnderMemoryLimit asks all at once, and reads the memory of the server until the last answer.
func askUnderMemoryLimit(server *program.Server, times int, ask func() api.Answer) ([]api.Answer, error) {
	var answers []api.Answer

	finished := make(chan struct{})

	go func() {
		defer close(finished)

		answers = atOnce(times, ask)
	}()

	most, err := mostMemoryUntil(finished, server)
	if most > memoryOfServer {
		err = errors.Join(err, fmt.Errorf(
			"the server took %d MB: a container of 256 MB kills it", most/megabyte,
		))
	}

	<-finished

	return answers, err
}

func mostMemoryUntil(finished <-chan struct{}, server *program.Server) (int64, error) {
	const readingPause = 50 * time.Millisecond

	var most int64

	for {
		memory, err := server.MemoryInUse()
		if err != nil {
			return most, err
		}

		most = max(most, memory)

		select {
		case <-finished:
			return most, nil
		case <-time.After(readingPause):
		}
	}
}
