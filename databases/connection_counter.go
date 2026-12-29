package databases

import (
	"context"
	"net"
	"sync/atomic"
)

// ConnectionCounter is an address that counts the connections it receives, and closes each at once.
type ConnectionCounter struct {
	listener    net.Listener
	connections atomic.Int64
}

// NewConnectionCounter opens a free port of this machine.
func NewConnectionCounter(ctx context.Context) (*ConnectionCounter, error) {
	listener, err := new(net.ListenConfig).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}

	counter := &ConnectionCounter{listener: listener}

	go counter.accept()

	return counter, nil
}

// HostAndPort is where the counter listens.
func (c *ConnectionCounter) HostAndPort() string {
	return c.listener.Addr().String()
}

// Connections is the number of connections since the start.
func (c *ConnectionCounter) Connections() int64 {
	return c.connections.Load()
}

// Close ends the counter.
func (c *ConnectionCounter) Close() error {
	return c.listener.Close()
}

func (c *ConnectionCounter) accept() {
	for {
		caller, err := c.listener.Accept()
		if err != nil {
			return
		}

		c.connections.Add(1)

		if caller.Close() != nil {
			return
		}
	}
}
