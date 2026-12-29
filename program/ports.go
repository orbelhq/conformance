package program

import (
	"context"
	"crypto/rand"
	"errors"
	"math/big"
	"net"
	"strconv"
)

// Linux, macOS and Windows take the port of an outgoing call above 32767. A server that starts slowly would lose such
// a port to a call of another check.
const (
	firstPort = 10000
	lastPort  = 32767
	portTries = 100
)

func freePort(ctx context.Context) (string, error) {
	for range portTries {
		drawn, err := rand.Int(rand.Reader, big.NewInt(lastPort-firstPort+1))
		if err != nil {
			return "", err
		}

		port := strconv.FormatInt(firstPort+drawn.Int64(), 10)
		if listener, err := new(net.ListenConfig).Listen(ctx, "tcp", "127.0.0.1:"+port); err == nil {
			return port, listener.Close()
		}
	}

	return "", errors.New("no free port from 10000 to 32767")
}
