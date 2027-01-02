package api

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"
)

const (
	// receptionBuffer is small: the server sees soon that its caller does not read.
	receptionBuffer = 64 << 10

	// pieceLimit is far over the time that a server needs to send a piece to a caller that waits for it.
	pieceLimit = 10 * time.Second
)

// OpenAnswer is an answer whose headers came, and whose body waits until somebody reads it.
type OpenAnswer struct {
	RequestID string
	// Received is the number of bytes of the body that were read.
	Received int64

	connection net.Conn
	body       io.Reader
}

// GetSlowly asks an address, and lets the caller read the body at its own pace. Then it leaves the server.
func (c Client) GetSlowly(
	ctx context.Context, path string, headers map[string]string, receive func(*OpenAnswer) error,
) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+c.Address+path, nil)
	if err != nil {
		return err
	}

	answer := &OpenAnswer{RequestID: rand.Text()}
	request.Header.Set("X-Request-Id", answer.RequestID)

	for name, value := range headers {
		request.Header.Set(name, value)
	}

	transport := &http.Transport{DialContext: answer.dial, DisableCompression: true}
	defer transport.CloseIdleConnections()

	response, err := transport.RoundTrip(request)
	if err != nil {
		return fmt.Errorf("no answer: %w", err)
	}

	answer.body = response.Body

	return errors.Join(receive(answer), response.Body.Close())
}

func (a *OpenAnswer) dial(ctx context.Context, network, address string) (net.Conn, error) {
	connection, err := new(net.Dialer).DialContext(ctx, network, address)
	if err != nil {
		return nil, err
	}

	a.connection = connection

	socket, isTCP := connection.(*net.TCPConn)
	if !isTCP {
		return nil, errors.Join(errors.New("the connection is not a TCP one"), connection.Close())
	}

	return connection, socket.SetReadBuffer(receptionBuffer)
}

// Next reads this number of bytes of the body. It gives fewer of them with an error.
func (a *OpenAnswer) Next(size int) (string, error) {
	if err := a.connection.SetReadDeadline(time.Now().Add(pieceLimit)); err != nil {
		return "", err
	}

	piece := make([]byte, size)
	count, err := io.ReadFull(a.body, piece)
	a.Received += int64(count)

	return string(piece[:count]), err
}

// SkipRest reads what is still on its way, and keeps none of it. It gives no error when the body is whole.
func (a *OpenAnswer) SkipRest() error {
	if err := a.connection.SetReadDeadline(time.Now().Add(pieceLimit)); err != nil {
		return err
	}

	count, err := io.Copy(io.Discard, a.body)
	a.Received += count

	return err
}

// SendEmptyLine writes what a server skips before a request (RFC 9112, section 2.2).
func (a *OpenAnswer) SendEmptyLine() error {
	_, err := a.connection.Write([]byte("\r\n"))

	return err
}

// Leave closes the connection, even when a part of the answer is still on its way.
func (a *OpenAnswer) Leave() error {
	return a.connection.Close()
}
