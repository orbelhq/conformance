package checks

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/orbelhq/conformance/api"
)

// steadyLoad is what several senders ask to one server, always at the same rate.
type steadyLoad struct {
	client  api.Client
	start   time.Time
	answers atomic.Int64
}

// send asks until it is told to stop. The same callers come back, with new values that nothing has to keep.
func (l *steadyLoad) send(ctx context.Context, sender int) error {
	const (
		callers      = 200
		longestReply = 10 * time.Second
	)

	ticks := time.NewTicker(senderPeriod)
	defer ticks.Stop()

	for number := sender; ; number += senders {
		select {
		case <-ctx.Done():
			return nil
		case <-ticks.C:
		}

		kinds := steadyRequests()
		one := kinds[number/senders%len(kinds)]
		one.request.Headers["X-Forwarded-For"] = "203.0.113." + strconv.Itoa(number%callers)

		limited, end := context.WithTimeout(ctx, longestReply)
		err := l.client.Send(limited, one.request).Is(one.status)

		end()

		if err != nil && ctx.Err() == nil {
			return fmt.Errorf("the load, sender %d, request %d: %w", sender, number, err)
		}

		l.answers.Add(1)
	}
}

// wasSteady refuses a measure that a slow server, or a slow machine, made under a smaller load.
func (l *steadyLoad) wasSteady() error {
	expected := int64(time.Since(l.start)/senderPeriod) * senders
	if answers := l.answers.Load(); answers < expected*9/10 {
		return fmt.Errorf("the load had %d answers, expected %d: the memory was not measured under it", answers, expected)
	}

	return nil
}

type steadyRequest struct {
	request api.Request
	status  int
}

func steadyRequests() []steadyRequest {
	unknown := randomText()
	ask := func(method, path, body string) api.Request {
		return api.Request{Method: method, Path: path, Body: body, Headers: map[string]string{}}
	}

	return []steadyRequest{
		{ask(http.MethodGet, countries+"FR", ""), http.StatusOK},
		{ask(http.MethodGet, "/v1/"+unknown, ""), http.StatusNotFound},
		{ask(http.MethodPost, visits, visitBody(field("email", unknown))), http.StatusUnprocessableEntity},
		{ask(http.MethodPost, failures, "{"+field("text", unknown)+"}"), http.StatusInternalServerError},
		{withKey(newIdempotencyKey(), parcels, parcelBody(field("label", unknown))), http.StatusCreated},
	}
}
