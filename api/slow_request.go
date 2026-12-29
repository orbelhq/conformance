package api

import (
	"context"
	"errors"
	"fmt"
	"net"
	"time"
)

// SlowRequest is a caller that sends a piece of its request every second, and never ends it.
type SlowRequest struct {
	Start        string
	RepeatedPart string
}

// SendSlowly sends the request until the server cuts it, and says how long the server waited.
func (c Client) SendSlowly(ctx context.Context, request SlowRequest, limit time.Duration) (time.Duration, error) {
	started := time.Now()

	connection, err := new(net.Dialer).DialContext(ctx, "tcp", c.Address)
	if err != nil {
		return 0, err
	}

	_, err = connection.Write([]byte(request.Start))
	cut := closedConnection(connection)

	for err == nil {
		select {
		case <-cut:
			return time.Since(started), connection.Close()
		case <-time.After(time.Second):
			_, err = connection.Write([]byte(request.RepeatedPart))
		}

		if time.Since(started) > limit {
			return 0, errors.Join(fmt.Errorf("the server still waits after %s", limit), connection.Close())
		}
	}

	return time.Since(started), connection.Close()
}

// closedConnection closes the channel once the server answered, or left: both end the wait.
func closedConnection(connection net.Conn) <-chan struct{} {
	cut := make(chan struct{})

	go func() {
		defer close(cut)

		// An error is the end of the connection too.
		if _, err := connection.Read(make([]byte, 1)); err != nil {
			return
		}
	}()

	return cut
}
