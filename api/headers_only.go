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
func (c Client) SendHeadersOnly(ctx context.Context, request Request, size int) (int, error) {
	connection, err := new(net.Dialer).DialContext(ctx, "tcp", c.Address)
	if err != nil {
		return 0, err
	}

	head := fmt.Sprintf(
		"%s %s HTTP/1.1\r\nHost: %s\r\nContent-Type: application/json\r\nContent-Length: %d\r\n",
		request.Method, request.Path, c.Address, size,
	)
	for name, value := range request.Headers {
		head += name + ": " + value + "\r\n"
	}

	status, err := sendHeaders(connection, head+"\r\n")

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
