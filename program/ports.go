package program

import (
	"context"
	"crypto/rand"
	"errors"
	"math/big"
	"net"
	"strconv"
	"sync"
	"syscall"
)

// Linux, macOS and Windows take the port of an outgoing call above 32767. A server that starts slowly would lose such
// a port to a call of another check.
const (
	firstPort = 10000
	lastPort  = 32767
	portCount = lastPort - firstPort + 1
)

// freePorts gives each port once. Some servers share a port that another one has: the system refuses nothing, and a
// check would receive the answers of its neighbor.
type freePorts struct {
	mutex sync.Mutex
	start int
	tried int
}

// newFreePorts starts anywhere, so that two suites on one machine rarely try the same ports.
func newFreePorts() (*freePorts, error) {
	start, err := rand.Int(rand.Reader, big.NewInt(portCount))
	if err != nil {
		return nil, err
	}

	return &freePorts{start: int(start.Int64())}, nil
}

func (f *freePorts) take(ctx context.Context) (string, error) {
	f.mutex.Lock()
	defer f.mutex.Unlock()

	for f.tried < portCount {
		port := strconv.Itoa(firstPort + (f.start+f.tried)%portCount)
		f.tried++

		listener, err := new(net.ListenConfig).Listen(ctx, "tcp", "127.0.0.1:"+port)
		if err == nil {
			return port, listener.Close()
		}

		if !errors.Is(err, syscall.EADDRINUSE) {
			return "", err
		}
	}

	return "", errors.New("no port is left from 10000 to 32767")
}
