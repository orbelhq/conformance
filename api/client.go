// Package api asks the witness, and checks the shape of its answers.
package api

import (
	"context"
	"crypto/rand"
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
	request, err := http.NewRequestWithContext(
		ctx,
		asked.Method,
		"http://"+c.Address+asked.Path,
		strings.NewReader(asked.Body),
	)
	if err != nil {
		return Answer{failure: err}
	}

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
	sent := request.Header.Get("X-Request-Id")
	name := request.Method + " " + request.URL.Path

	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return Answer{failure: fmt.Errorf("%s: no answer: %w", name, err)}
	}

	body, err := io.ReadAll(io.LimitReader(response.Body, biggestAnswer))
	if err != nil {
		return Answer{failure: fmt.Errorf("%s: the answer is cut: %w", name, err)}
	}

	return Answer{
		Status:    response.StatusCode,
		Headers:   response.Header,
		Body:      string(body),
		RequestID: sent,
		name:      name,
		failure:   response.Body.Close(),
	}
}
