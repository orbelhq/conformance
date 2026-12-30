package checks

import (
	"context"
	"errors"
	"net"
	"syscall"
	"time"
)

// fullListener is a place whose queue is full: the system answers nothing to a new connection.
type fullListener struct {
	address string
	waiting []net.Conn
	net.Listener
}

func openFullListener(ctx context.Context) (*fullListener, error) {
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}

	full := &fullListener{address: listener.Addr().String(), Listener: listener}

	if err := errors.Join(shortenQueue(listener), full.fill(ctx)); err != nil {
		return nil, errors.Join(err, full.close())
	}

	return full, nil
}

func shortenQueue(listener net.Listener) error {
	socket, isTCP := listener.(*net.TCPListener)
	if !isTCP {
		return errors.New("the listener is not a TCP one")
	}

	raw, err := socket.SyscallConn()
	if err != nil {
		return err
	}

	var refused error

	err = raw.Control(func(descriptor uintptr) { refused = syscall.Listen(int(descriptor), 0) })

	return errors.Join(err, refused)
}

// fill opens connections that nobody accepts, until one has to wait.
func (f *fullListener) fill(ctx context.Context) error {
	const most = 100

	dialer := net.Dialer{Timeout: 500 * time.Millisecond}

	for range most {
		connection, err := dialer.DialContext(ctx, "tcp4", f.address)

		var failure net.Error
		if errors.As(err, &failure) && failure.Timeout() {
			return nil
		}

		if err != nil {
			return err
		}

		f.waiting = append(f.waiting, connection)
	}

	return errors.New("the queue of a listener is never full on this system")
}

func (f *fullListener) close() error {
	failures := []error{f.Close()}
	for _, connection := range f.waiting {
		failures = append(failures, connection.Close())
	}

	return errors.Join(failures...)
}
