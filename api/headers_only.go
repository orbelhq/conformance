package api

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"time"
)

// refusalLimit is far under the time that a server gives to a body.
const refusalLimit = 5 * time.Second

// SendHeadersOnly says that a body of this size comes, sends none of it, and gives the answer. The body is JSON when
// the request does not say its type.
func (c Client) SendHeadersOnly(ctx context.Context, request Request, size int) Answer {
	connection, err := new(net.Dialer).DialContext(ctx, "tcp", c.Address)
	if err != nil {
		return Failed(err)
	}

	headers := map[string]string{"Host": c.Address, "Content-Type": "application/json"}
	maps.Copy(headers, request.Headers)

	head := fmt.Sprintf("%s %s HTTP/1.1\r\nContent-Length: %d\r\n", request.Method, request.Path, size)
	for name, value := range headers {
		head += name + ": " + value + "\r\n"
	}

	response, err := sendHeaders(connection, head+"\r\n")
	if err != nil {
		return Failed(errors.Join(err, connection.Close()))
	}

	answer := read(response, Answer{name: request.Method + " " + request.Path})
	answer.failure = errors.Join(answer.failure, connection.Close())

	return answer
}

func sendHeaders(connection net.Conn, head string) (*http.Response, error) {
	if err := connection.SetDeadline(time.Now().Add(refusalLimit)); err != nil {
		return nil, err
	}

	if _, err := connection.Write([]byte(head)); err != nil {
		return nil, err
	}

	response, err := http.ReadResponse(bufio.NewReader(connection), nil)
	if err != nil {
		return nil, fmt.Errorf("no answer before the body: %w", err)
	}

	return response, nil
}
