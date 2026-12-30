// Package sentry receives what a program sends to a service that speaks as Sentry does.
package sentry

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
)

type itemHeader struct {
	Type   string `json:"type"`
	Length *int   `json:"length"`
}

// parseEnvelope gives the failures of an envelope, and the types of its other items, such as `session`.
func parseEnvelope(envelope []byte) ([]Failure, []string, error) {
	_, rest, _ := bytes.Cut(envelope, []byte("\n"))

	var (
		failures []Failure
		others   []string
	)

	for len(bytes.TrimSpace(rest)) > 0 {
		var (
			header  itemHeader
			payload []byte
			err     error
		)

		first, more, _ := bytes.Cut(rest, []byte("\n"))
		if err = json.Unmarshal(first, &header); err != nil {
			return nil, nil, fmt.Errorf("the header of an item: %w", err)
		}

		payload, rest, err = header.splitPayload(more)
		if err != nil {
			return nil, nil, err
		}

		if header.Type != "event" {
			others = append(others, header.Type)

			continue
		}

		var failure Failure
		if err := json.Unmarshal(payload, &failure); err != nil {
			return nil, nil, fmt.Errorf("an event: %w", err)
		}

		failures = append(failures, failure)
	}

	return failures, others, nil
}

// splitPayload gives the payload of an item, and what follows it. Without a length, the payload ends with its line.
func (h itemHeader) splitPayload(text []byte) (payload, rest []byte, err error) {
	if h.Length == nil {
		payload, rest, _ = bytes.Cut(text, []byte("\n"))

		return payload, rest, nil
	}

	if *h.Length < 0 || *h.Length > len(text) {
		return nil, nil, errors.New("an item is shorter than its length")
	}

	return text[:*h.Length], bytes.TrimPrefix(text[*h.Length:], []byte("\n")), nil
}
