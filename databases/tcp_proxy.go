package databases

import (
	"context"
	"errors"
	"io"
	"maps"
	"net"
	"slices"
	"sync"
)

// TCPProxy stands between a server and a database. It can cut every connection, or keep them open and silent.
type TCPProxy struct {
	listener net.Listener
	target   string

	mutex       sync.Mutex
	state       proxyState
	changed     chan struct{}
	connections map[net.Conn]struct{}
	connected   int
}

type proxyState int

const (
	open proxyState = iota
	cut
	frozen
)

// NewTCPProxy sends to this address, a host and a port, everything that it receives.
func NewTCPProxy(ctx context.Context, target string) (*TCPProxy, error) {
	listener, err := new(net.ListenConfig).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}

	proxy := &TCPProxy{
		listener:    listener,
		target:      target,
		changed:     make(chan struct{}),
		connections: map[net.Conn]struct{}{},
	}

	go proxy.accept(ctx)

	return proxy, nil
}

// HostAndPort is where the proxy answers.
func (p *TCPProxy) HostAndPort() string {
	return p.listener.Addr().String()
}

// ConnectionCount is the number of connections that the server keeps to the proxy.
func (p *TCPProxy) ConnectionCount() int {
	p.mutex.Lock()
	defer p.mutex.Unlock()

	return p.connected
}

func (p *TCPProxy) countConnection(change int) {
	p.mutex.Lock()
	defer p.mutex.Unlock()

	p.connected += change
}

// Restore lets everything pass again.
func (p *TCPProxy) Restore() {
	p.change(open)
}

// Cut closes every connection, and each new one at once.
func (p *TCPProxy) Cut() {
	p.change(cut)
	p.closeConnections()
}

// Freeze keeps the connections, accepts new ones, and lets nothing pass.
func (p *TCPProxy) Freeze() {
	p.change(frozen)
}

// Close ends the proxy.
func (p *TCPProxy) Close() error {
	p.Cut()

	return p.listener.Close()
}

func (p *TCPProxy) change(state proxyState) {
	p.mutex.Lock()
	defer p.mutex.Unlock()

	p.state = state

	close(p.changed)
	p.changed = make(chan struct{})
}

func (p *TCPProxy) closeConnections() {
	p.mutex.Lock()
	kept := slices.Collect(maps.Keys(p.connections))
	p.mutex.Unlock()

	for _, connection := range kept {
		p.closeConnection(connection)
	}
}

// closeConnection closes it once, even when both sides of the proxy ask for it.
func (p *TCPProxy) closeConnection(connection net.Conn) {
	p.mutex.Lock()
	defer p.mutex.Unlock()

	delete(p.connections, connection)

	// The other side can have left already: there is nothing more to close.
	if err := connection.Close(); err != nil {
		return
	}
}

func (p *TCPProxy) accept(ctx context.Context) {
	for {
		caller, err := p.listener.Accept()
		if err != nil {
			return
		}

		go p.serve(ctx, caller)
	}
}

func (p *TCPProxy) serve(ctx context.Context, caller net.Conn) {
	p.countConnection(1)
	defer p.countConnection(-1)
	defer p.closeConnection(caller)

	if !p.keep(caller) || !p.waitUntilOpen() {
		return
	}

	database, err := new(net.Dialer).DialContext(ctx, "tcp", p.target)
	if err != nil {
		return
	}

	defer p.closeConnection(database)

	if !p.keep(database) {
		return
	}

	ended := make(chan struct{}, 2)
	copyUntilTheEnd := func(to io.Writer, from io.Reader) {
		p.copy(to, from)

		ended <- struct{}{}
	}

	go copyUntilTheEnd(database, caller)
	go copyUntilTheEnd(caller, database)

	<-ended
}

// copy sends what it reads once the proxy is open, until one side leaves.
func (p *TCPProxy) copy(to io.Writer, from io.Reader) {
	piece := make([]byte, 32*1024)

	for {
		size, err := from.Read(piece)
		if size > 0 && p.waitUntilOpen() {
			_, failure := to.Write(piece[:size])
			err = errors.Join(err, failure)
		}

		if err != nil {
			return
		}
	}
}

// waitUntilOpen waits while the proxy is frozen. It answers false once the proxy is cut.
func (p *TCPProxy) waitUntilOpen() bool {
	for {
		p.mutex.Lock()
		state, changed := p.state, p.changed
		p.mutex.Unlock()

		if state != frozen {
			return state == open
		}

		<-changed
	}
}

// keep remembers a connection, unless the proxy is cut.
func (p *TCPProxy) keep(connection net.Conn) bool {
	p.mutex.Lock()
	defer p.mutex.Unlock()

	if p.state == cut {
		return false
	}

	p.connections[connection] = struct{}{}

	return true
}
