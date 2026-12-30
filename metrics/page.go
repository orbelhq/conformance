// Package metrics reads the numbers that a core shows to Prometheus.
package metrics

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"mime"
	"net/http"
	"slices"
	"strings"

	"github.com/orbelhq/conformance/api"
)

// Labels are the names and the values that tell the series of one metric apart.
type Labels map[string]string

// Series is one line of numbers of `/metrics`.
type Series struct {
	Name   string
	Labels Labels
	Value  float64
}

func (s Series) has(name string, labels Labels) bool {
	if s.Name != name {
		return false
	}

	for label, value := range labels {
		if s.Labels[label] != value {
			return false
		}
	}

	return true
}

// Page holds the series of `/metrics`, in their order.
type Page []Series

// Read reads the metrics at this address, and refuses what is not the text format of Prometheus.
func Read(ctx context.Context, address string) (Page, error) {
	// On a new connection, another process of the server can answer.
	answer := api.Client{Address: address}.Send(ctx, api.Request{
		Method: http.MethodGet, Path: "/metrics", Headers: map[string]string{"Connection": "close"},
	})
	if err := answer.Is(http.StatusOK); err != nil {
		return nil, err
	}

	if format, _, err := mime.ParseMediaType(answer.Headers.Get("Content-Type")); err != nil || format != "text/plain" {
		return nil, answer.Wrong("the type is %q, expected text/plain", answer.Headers.Get("Content-Type"))
	}

	return parse(answer.Body)
}

func parse(text string) (Page, error) {
	if !strings.HasSuffix(text, "\n") {
		return nil, errors.New("the last line of the metrics has no end")
	}

	var page Page

	reader := newLineReader()
	known := map[string]bool{}

	for line := range strings.Lines(text) {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		one, err := reader.read(line)
		if err != nil {
			return nil, fmt.Errorf("the line %s: %w", line, err)
		}

		// Two lines are the same series when only the order of their labels changes.
		identity := fmt.Sprintf("%s%q", one.Name, one.Labels)
		if known[identity] {
			return nil, fmt.Errorf("two lines of the metrics are the same series: %s", line)
		}

		known[identity] = true
		page = append(page, one)
	}

	return page, nil
}

// All gives the series that have this name and these labels, whatever their other labels.
func (p Page) All(name string, labels Labels) []Series {
	return slices.DeleteFunc(slices.Clone(p), func(one Series) bool { return !one.has(name, labels) })
}

// Value gives the number of the only series that has this name and these labels.
func (p Page) Value(name string, labels Labels) (float64, error) {
	found := p.All(name, labels)
	if len(found) != 1 {
		return 0, fmt.Errorf("%d series are %s%v, expected 1: %v", len(found), name, labels, found)
	}

	return found[0].Value, nil
}

// Is checks the number of the only series that has this name and these labels.
func (p Page) Is(expected float64, name string, labels Labels) error {
	value, err := p.Value(name, labels)
	if err == nil && value != expected {
		err = fmt.Errorf("%s%v is %g, expected %g", name, labels, value, expected)
	}

	return err
}

// HidesFromLabels refuses a label that holds one of these texts, which come from the callers.
func (p Page) HidesFromLabels(texts ...string) error {
	for _, one := range p {
		values := strings.Join(slices.Collect(maps.Values(one.Labels)), "\n")
		if slices.ContainsFunc(texts, func(text string) bool { return strings.Contains(values, text) }) {
			return fmt.Errorf("a label of %s holds what a caller sent: %v", one.Name, one.Labels)
		}
	}

	return nil
}

// HasOnlyLabels refuses a series of this metric whose labels do not have exactly these names.
func (p Page) HasOnlyLabels(metric string, names ...string) error {
	for _, one := range p.All(metric, nil) {
		found := slices.Sorted(maps.Keys(one.Labels))
		if !slices.Equal(found, slices.Sorted(slices.Values(names))) {
			return fmt.Errorf("the labels of %s are %q, expected %q", metric, found, names)
		}
	}

	return nil
}
