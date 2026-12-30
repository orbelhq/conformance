package program

import (
	"net"
	"strconv"
	"testing"
)

func TestGivesEachPortOnce(t *testing.T) {
	t.Parallel()

	ports := freePorts{start: portCount - 2}
	given := map[string]bool{}

	for range 5 {
		port, err := ports.take(t.Context())
		if err != nil {
			t.Fatal(err)
		}

		if given[port] {
			t.Fatalf("the port %s came twice", port)
		}

		given[port] = true
	}
}

func TestSkipsAPortThatIsTaken(t *testing.T) {
	t.Parallel()

	listener, place := holdPort(t)
	taken := strconv.Itoa(firstPort + place)
	ports := freePorts{start: place}

	port, err := ports.take(t.Context())
	if err != nil || port == taken {
		t.Errorf("the port is %q with the error %v, expected another one than %s", port, err, taken)
	}

	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
}

// holdPort listens on a port of the range, and gives its place there. The port is never released before the end of the
// test: another program could take it in between.
func holdPort(t *testing.T) (net.Listener, int) {
	t.Helper()

	for place := range portCount {
		address := "127.0.0.1:" + strconv.Itoa(firstPort+place)

		listener, err := new(net.ListenConfig).Listen(t.Context(), "tcp", address)
		if err == nil {
			return listener, place
		}
	}

	t.Fatal("no port of the range is free")

	return nil, 0
}

func TestSaysThatNoPortIsLeft(t *testing.T) {
	t.Parallel()

	ports := freePorts{tried: portCount}
	if port, err := ports.take(t.Context()); err == nil {
		t.Errorf("the port %s came after the last one", port)
	}
}
