package databases

import (
	"net"
	"testing"
	"time"
)

func TestCountsEachConnection(t *testing.T) {
	counter, err := NewConnectionCounter(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	for range 2 {
		caller, err := new(net.Dialer).DialContext(t.Context(), "tcp", counter.HostAndPort())
		if err != nil {
			t.Fatal(err)
		}

		if err := caller.Close(); err != nil {
			t.Fatal(err)
		}
	}

	for limit := time.Now().Add(5 * time.Second); counter.Connections() < 2 && time.Now().Before(limit); {
		time.Sleep(time.Millisecond)
	}

	if connections := counter.Connections(); connections != 2 {
		t.Errorf("the counter received %d connections, expected 2", connections)
	}

	if err := counter.Close(); err != nil {
		t.Fatal(err)
	}
}
