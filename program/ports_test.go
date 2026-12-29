package program

import (
	"net"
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

	first, err := newFreePorts()
	if err != nil {
		t.Fatal(err)
	}

	taken, err := first.take(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	listener, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:"+taken)
	if err != nil {
		t.Fatal(err)
	}

	second := freePorts{start: first.start}

	port, err := second.take(t.Context())
	if err != nil || port == taken {
		t.Errorf("the port is %q with the error %v, expected another one than %s", port, err, taken)
	}

	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestSaysThatNoPortIsLeft(t *testing.T) {
	t.Parallel()

	ports := freePorts{tried: portCount}
	if port, err := ports.take(t.Context()); err == nil {
		t.Errorf("the port %s came after the last one", port)
	}
}
