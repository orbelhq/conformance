package api

import (
	"encoding/json"
	"fmt"
	"mime"
	"net/http"
)

const shownLength = 300

// Answer is what the API sent back, or why nothing came.
type Answer struct {
	Status    int
	Headers   http.Header
	Body      string
	RequestID string

	name    string
	failure error
}

// Failed is what a request gives when it could not leave.
func Failed(why error) Answer {
	return Answer{failure: why}
}

// Failure says why no answer came.
func (a Answer) Failure() error {
	return a.failure
}

// Is checks the status.
func (a Answer) Is(status int) error {
	if a.failure != nil {
		return a.failure
	}

	if a.Status != status {
		return a.Wrong("the status is %d, expected %d", a.Status, status)
	}

	return nil
}

// Read checks the status, then reads the JSON of the answer.
func (a Answer) Read(status int, into any) error {
	if err := a.Is(status); err != nil {
		return err
	}

	if err := a.hasType("application/json"); err != nil {
		return err
	}

	if err := json.Unmarshal([]byte(a.Body), into); err != nil {
		return a.Wrong("the body is not the expected JSON: %w", err)
	}

	return nil
}

// CheckHeader refuses an answer whose header has another value, or is absent.
func (a Answer) CheckHeader(name, value string) error {
	if a.failure != nil {
		return a.failure
	}

	if found := a.Headers.Get(name); found != value {
		return a.Wrong("%s is %q, expected %q", name, found, value)
	}

	return nil
}

// Wrong is an error that shows what was asked and what came.
func (a Answer) Wrong(format string, values ...any) error {
	body := a.Body
	if len(body) > shownLength {
		body = body[:shownLength] + "…"
	}

	return fmt.Errorf("%s: %w. Body: %s", a.name, fmt.Errorf(format, values...), body)
}

func (a Answer) hasType(expected string) error {
	found, _, err := mime.ParseMediaType(a.Headers.Get("Content-Type"))
	if err != nil || found != expected {
		return a.Wrong("Content-Type is %q, expected %q", a.Headers.Get("Content-Type"), expected)
	}

	return nil
}
