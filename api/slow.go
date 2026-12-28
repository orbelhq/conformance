package api

import (
	"context"
	"errors"
	"fmt"
	"net"
	"time"
)

// Drip is a caller that sends a piece of its request every second, and never ends it.
type Drip struct {
	Start string
	Piece string
}

// Hold sends the drip until the server cuts it, and says how long the server waited.
func (c Client) Hold(ctx context.Context, drip Drip, limit time.Duration) (time.Duration, error) {
	started := time.Now()

	connection, err := new(net.Dialer).DialContext(ctx, "tcp", c.Address)
	if err != nil {
		return 0, err
	}

	_, err = connection.Write([]byte(drip.Start))
	cut := cutOf(connection)

	for err == nil {
		select {
		case <-cut:
			return time.Since(started), connection.Close()
		case <-time.After(time.Second):
			_, err = connection.Write([]byte(drip.Piece))
		}

		if time.Since(started) > limit {
			return 0, errors.Join(fmt.Errorf("the server still waits after %s", limit), connection.Close())
		}
	}

	return time.Since(started), connection.Close()
}

// cutOf closes the channel once the server answered, or left: both end the wait.
func cutOf(connection net.Conn) <-chan struct{} {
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
