package checks

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

func outgoingCalls() []Check {
	return []Check{
		{Says: "calls no private address, whatever the way to write it", Rules: []string{"P16", "X11"}, Step: 6, Run: callsNothingPrivate},
		{Says: "follows no redirection to a private address", Rules: []string{"P16", "X11"}, Step: 6, Run: followsNoRedirection},
		{Says: "answers 503 when a service cannot be reached", Rules: []string{"H25"}, Step: 6, Run: saysThatAServiceIsAway},
		{Says: "refuses to start with a private service that has no port", Rules: []string{"P16", "L9"}, Step: 6, Run: refusesAWrongService},
	}
}

// secret is a service of the machine that nobody declared. It counts each connection, even one that says nothing.
type secret struct {
	server  *httptest.Server
	visited atomic.Int32
}

func openSecret() *secret {
	opened := &secret{server: httptest.NewUnstartedServer(http.NotFoundHandler())}
	opened.server.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			opened.visited.Add(1)
		}
	}
	opened.server.Start()

	return opened
}

func (s *secret) port() string {
	return s.server.URL[strings.LastIndex(s.server.URL, ":")+1:]
}

func (s *secret) stayedAlone() error {
	if visits := s.visited.Load(); visits != 0 {
		return fmt.Errorf("the core connected %d times to a private address", visits)
	}

	return nil
}

func callsNothingPrivate(ctx context.Context, bench Bench) error {
	hidden := openSecret()
	defer hidden.server.Close()

	address, _, err := register(ctx, bench.API())
	if err != nil {
		return err
	}

	failures := []error{}

	for _, host := range []string{"127.0.0.1", "localhost", "127.1", "2130706433", "0x7f000001", "0.0.0.0", "[::1]", "[::ffff:127.0.0.1]"} {
		for _, scheme := range []string{"http://", "https://"} {
			failures = append(failures, isRefused(ctx, bench.API(), address, scheme+host+":"+hidden.port()+"/"))
		}
	}

	return errors.Join(append(failures, hidden.stayedAlone())...)
}

func isRefused(ctx context.Context, client api.Client, address, url string) error {
	answer := client.Post(ctx, address+"/calls", "{"+field("url", url)+"}")
	if answer.Failure() == nil && answer.Status < http.StatusInternalServerError {
		return answer.Wrong("the call to %s was not refused", url)
	}

	return answer.Failure()
}

func followsNoRedirection(ctx context.Context, bench Bench) error {
	hidden := openSecret()
	defer hidden.server.Close()

	var received atomic.Int32

	friend := httptest.NewServer(http.HandlerFunc(func(answer http.ResponseWriter, _ *http.Request) {
		received.Add(1)
		answer.Header().Set("Location", hidden.server.URL)
		answer.WriteHeader(http.StatusTemporaryRedirect)
	}))
	defer friend.Close()

	return onServer(program.Settings{"PRIVATE_SERVICES": friend.Listener.Addr().String()}, func(ctx context.Context, server *program.Server) error {
		client := api.Client{Address: server.Address}

		address, _, err := register(ctx, client)
		if err != nil {
			return err
		}

		called := client.Post(ctx, address+"/calls", "{"+field("url", friend.URL)+"}").Failure()
		if called == nil && received.Load() != 1 {
			called = fmt.Errorf("the declared service received %d calls, expected 1", received.Load())
		}

		return errors.Join(called, hidden.stayedAlone())
	})(ctx, bench)
}

// saysThatAServiceIsAway declares a service that is closed: it did nothing, for sure.
func saysThatAServiceIsAway(ctx context.Context, bench Bench) error {
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()

	return onServer(program.Settings{"PRIVATE_SERVICES": closed.Listener.Addr().String()}, func(ctx context.Context, server *program.Server) error {
		client := api.Client{Address: server.Address}

		address, _, err := register(ctx, client)
		if err != nil {
			return err
		}

		answer := client.Post(ctx, address+"/calls", "{"+field("url", closed.URL)+"}")
		if err := answer.RefusesWith(http.StatusServiceUnavailable, "service_unavailable"); err != nil {
			return err
		}

		if answer.Headers.Get("Retry-After") == "" {
			return answer.Wrong("no Retry-After")
		}

		return nil
	})(ctx, bench)
}

func refusesAWrongService(ctx context.Context, bench Bench) error {
	return refusal{program.Settings{"PRIVATE_SERVICES": "receipts"}, []string{"PRIVATE_SERVICES", "receipts"}}.check(ctx, bench)
}
