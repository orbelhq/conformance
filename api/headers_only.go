package api

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"
)

// refusalLimit is far under the time that a server gives to a body.
const refusalLimit = 5 * time.Second

// SendHeadersOnly says that a JSON body of this size comes, sends none of it, and gives the status of the answer.
func (c Client) SendHeadersOnly(ctx context.Context, line string, size int) (int, error) {
	connection, err := new(net.Dialer).DialContext(ctx, "tcp", c.Address)
	if err != nil {
		return 0, err
	}

	status, err := sendHeaders(connection, fmt.Sprintf(
		"%s HTTP/1.1\r\nHost: %s\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n", line, c.Address, size,
	))

	return status, errors.Join(err, connection.Close())
}

func sendHeaders(connection net.Conn, head string) (int, error) {
	if err := connection.SetDeadline(time.Now().Add(refusalLimit)); err != nil {
		return 0, err
	}

	if _, err := connection.Write([]byte(head)); err != nil {
		return 0, err
	}

	response, err := http.ReadResponse(bufio.NewReader(connection), nil)
	if err != nil {
		return 0, fmt.Errorf("no answer before the body: %w", err)
	}

	return response.StatusCode, response.Body.Close()
}
