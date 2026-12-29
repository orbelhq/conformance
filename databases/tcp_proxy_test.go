package databases

import (
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestCutsFreezesAndRestores(t *testing.T) {
	proxy := newProxyToWebServer(t)

	for _, step := range []struct {
		change   func()
		expected bool
	}{{proxy.Restore, true}, {proxy.Cut, false}, {proxy.Restore, true}, {proxy.Freeze, false}, {proxy.Restore, true}} {
		step.change()

		if answersThroughProxy(t, proxy) != step.expected {
			t.Fatalf("the target answered: %t, expected %t", !step.expected, step.expected)
		}
	}

	if err := proxy.Close(); err != nil {
		t.Fatal(err)
	}

	if _, err := new(net.Dialer).DialContext(t.Context(), "tcp", proxy.HostAndPort()); err == nil {
		t.Fatal("the proxy still accepts a connection")
	}
}

func answersThroughProxy(t *testing.T, proxy *TCPProxy) bool {
	t.Helper()

	client := http.Client{Timeout: time.Second}
	defer client.CloseIdleConnections()

	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+proxy.HostAndPort(), http.NoBody)
	if err != nil {
		t.Fatal(err)
	}

	answer, err := client.Do(request)

	return err == nil && answer.Body.Close() == nil && answer.StatusCode == http.StatusNoContent
}

func TestCountsItsConnections(t *testing.T) {
	proxy := newProxyToWebServer(t)
	proxy.Freeze()

	for range 2 {
		caller, err := new(net.Dialer).DialContext(t.Context(), "tcp", proxy.HostAndPort())
		if err != nil {
			t.Fatal(err)
		}

		t.Cleanup(func() {
			if err := caller.Close(); err != nil {
				t.Error(err)
			}
		})
	}

	time.Sleep(time.Second / 10)

	if count := proxy.ConnectionCount(); count != 2 {
		t.Fatalf("the proxy counts %d connections, expected 2", count)
	}

	proxy.Cut()
	time.Sleep(time.Second / 10)

	if count := proxy.ConnectionCount(); count != 0 {
		t.Fatalf("the proxy counts %d connections after a cut, expected none", count)
	}

	if err := proxy.Close(); err != nil {
		t.Fatal(err)
	}
}

func newProxyToWebServer(t *testing.T) *TCPProxy {
	t.Helper()

	target := httptest.NewServer(http.HandlerFunc(func(answer http.ResponseWriter, _ *http.Request) {
		answer.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(target.Close)

	proxy, err := NewTCPProxy(t.Context(), target.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}

	return proxy
}
