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
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

func outgoingCalls() []Check {
	return []Check{
		{Says: "calls no private address, whatever the way to write it",
			Rules: []string{"P16", "X11"}, Step: 6, Run: callsNothingPrivate},
		{Says: "follows no redirection to a private address",
			Rules: []string{"P16", "X11"}, Step: 6, Run: followsNoRedirection},
		{Says: "answers 503 when a service cannot be reached",
			Rules: []string{"H25"}, Step: 6, Run: reportsAnUnavailableService},
		{Says: "refuses to start with a private service that has no port",
			Rules: []string{"P16", "L9"}, Step: 6, Run: refusesAWrongService},
	}
}

// privateService is a service of the machine that nobody declared. It counts each connection, even one that says
// nothing.
type privateService struct {
	server      *httptest.Server
	connections atomic.Int32
}

func startPrivateService() *privateService {
	return startCounting(httptest.NewUnstartedServer(http.NotFoundHandler()))
}

// startPrivateServiceOn is the same, at an address that the check chose.
func startPrivateServiceOn(ctx context.Context, address string) (*privateService, error) {
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", address)
	if err != nil {
		return nil, err
	}

	return startCounting(&httptest.Server{
		Listener: listener,
		Config:   &http.Server{Handler: http.NotFoundHandler(), ReadHeaderTimeout: time.Second},
	}), nil
}

// startCounting starts a server that counts its connections.
func startCounting(server *httptest.Server) *privateService {
	opened := &privateService{server: server}
	server.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			opened.connections.Add(1)
		}
	}
	server.Start()

	return opened
}

func (s *privateService) port() string {
	return s.server.URL[strings.LastIndex(s.server.URL, ":")+1:]
}

func (s *privateService) receivedNothing() error {
	if visits := s.connections.Load(); visits != 0 {
		return fmt.Errorf("the core connected %d times to a service that nobody declared", visits)
	}

	return nil
}

func callsNothingPrivate(ctx context.Context, witness Witness) error {
	hidden := startPrivateService()
	defer hidden.server.Close()

	address, _, err := register(ctx, witness.API())
	if err != nil {
		return err
	}

	failures := []error{}

	for _, host := range []string{
		"127.0.0.1", "localhost", "127.1", "2130706433", "0x7f000001", "0.0.0.0", "[::1]", "[::ffff:127.0.0.1]",
	} {
		for _, scheme := range []string{"http://", "https://"} {
			failures = append(failures, isRefused(ctx, witness.API(), address, scheme+host+":"+hidden.port()+"/"))
		}
	}

	return errors.Join(append(failures, hidden.receivedNothing())...)
}

func isRefused(ctx context.Context, client api.Client, address, url string) error {
	answer := client.Post(ctx, address+"/calls", "{"+field("url", url)+"}")
	if answer.Failure() == nil && answer.Status < http.StatusInternalServerError {
		return answer.Wrong("the call to %s was not refused", url)
	}

	return answer.Failure()
}

func followsNoRedirection(ctx context.Context, witness Witness) error {
	hidden := startPrivateService()
	defer hidden.server.Close()

	var received atomic.Int32

	friend := httptest.NewServer(http.HandlerFunc(func(answer http.ResponseWriter, _ *http.Request) {
		received.Add(1)
		answer.Header().Set("Location", hidden.server.URL)
		answer.WriteHeader(http.StatusTemporaryRedirect)
	}))
	defer friend.Close()

	return onServer(
		program.Settings{"ALLOWED_PRIVATE_HOSTS": friend.Listener.Addr().String()},
		func(ctx context.Context, server *program.Server) error {
			client := api.Client{Address: server.Address}

			address, _, err := register(ctx, client)
			if err != nil {
				return err
			}

			called := client.Post(ctx, address+"/calls", "{"+field("url", friend.URL)+"}").Failure()
			if called == nil && received.Load() != 1 {
				called = fmt.Errorf("the declared service received %d calls, expected 1", received.Load())
			}

			return errors.Join(called, hidden.receivedNothing())
		},
	)(ctx, witness)
}

// reportsAnUnavailableService declares a service that is closed: it did nothing, for sure.
func reportsAnUnavailableService(ctx context.Context, witness Witness) error {
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()

	return onServer(
		program.Settings{"ALLOWED_PRIVATE_HOSTS": closed.Listener.Addr().String()},
		func(ctx context.Context, server *program.Server) error {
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
		},
	)(ctx, witness)
}

func refusesAWrongService(ctx context.Context, witness Witness) error {
	return startRefusal{
		program.Settings{"ALLOWED_PRIVATE_HOSTS": "receipts"},
		[]string{"ALLOWED_PRIVATE_HOSTS", "receipts"},
	}.check(ctx, witness)
}
