// Package api asks the witness, and checks the shape of its answers.
package api

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

const biggestAnswer = 16 << 20

// Client asks one server.
type Client struct {
	Address string
}

// Request is what a caller sends.
type Request struct {
	Method  string
	Path    string
	Body    string
	Headers map[string]string
}

// Get reads an address.
func (c Client) Get(ctx context.Context, path string) Answer {
	return c.Send(ctx, Request{Method: http.MethodGet, Path: path})
}

// Post sends a JSON body.
func (c Client) Post(ctx context.Context, path, body string) Answer {
	return c.Send(ctx, Request{Method: http.MethodPost, Path: path, Body: body})
}

// Send asks anything. Without a header of the request, the usual one is sent: JSON, and a new X-Request-Id.
func (c Client) Send(ctx context.Context, asked Request) Answer {
	return c.SendWithBody(ctx, asked, strings.NewReader(asked.Body))
}

// SendWithBody does the same, with a body that is read little by little: a check can hold a part of it.
func (c Client) SendWithBody(ctx context.Context, asked Request, body io.Reader) Answer {
	request, err := http.NewRequestWithContext(
		ctx,
		asked.Method,
		"http://"+c.Address+asked.Path,
		body,
	)
	if err != nil {
		return Answer{failure: err}
	}

	request.ContentLength = int64(len(asked.Body))
	request.Header.Set("X-Request-Id", rand.Text())

	if asked.Body != "" {
		request.Header.Set("Content-Type", "application/json")
	}

	for name, value := range asked.Headers {
		request.Header.Set(name, value)
	}

	return receive(request)
}

func receive(request *http.Request) Answer {
	sent := Answer{RequestID: request.Header.Get("X-Request-Id"), name: request.Method + " " + request.URL.Path}

	response, err := http.DefaultClient.Do(request)
	if err != nil {
		sent.failure = fmt.Errorf("%s: no answer: %w", sent.name, err)

		return sent
	}

	return read(response, sent)
}

// read adds what came back to what is known of the request.
func read(response *http.Response, sent Answer) Answer {
	body, err := io.ReadAll(io.LimitReader(response.Body, biggestAnswer))
	if err != nil {
		err = fmt.Errorf("%s: the answer is cut: %w", sent.name, err)
	}

	sent.Status, sent.Headers, sent.Body = response.StatusCode, response.Header, string(body)
	sent.failure = errors.Join(err, response.Body.Close())

	return sent
}
