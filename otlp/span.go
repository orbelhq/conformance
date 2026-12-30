// Package otlp receives the traces that a program sends in the protocol of OpenTelemetry.
package otlp

import (
	"encoding/base64"
	"encoding/hex"
	"slices"
	"strings"

	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
)

const (
	// Server is the kind of a request that arrives.
	Server = tracepb.Span_SPAN_KIND_SERVER
	// Client is the kind of a call that leaves.
	Client = tracepb.Span_SPAN_KIND_CLIENT
)

// Span is one part of a trace.
type Span struct {
	Trace  string
	ID     string
	Parent string
	Name   string
	Kind   tracepb.Span_SpanKind
	// Start and End are in nanoseconds since 1970.
	Start uint64
	End   uint64
	// Attributes has their names only.
	Attributes []string
}

// Has says whether the span has an attribute with this name.
func (s Span) Has(attribute string) bool {
	return slices.Contains(s.Attributes, attribute)
}

// identifierWriter writes the identifier of a span as the logs do, in small hexadecimal.
type identifierWriter func([]byte) string

// identifierFromJSON gives back what the JSON form of the protocol wrote: it uses hexadecimal, where the usual reader
// of JSON for these messages expects base 64.
func identifierFromJSON(read []byte) string {
	return strings.ToLower(base64.StdEncoding.EncodeToString(read))
}

func identifierFromProtobuf(read []byte) string {
	return hex.EncodeToString(read)
}

// spansOf reads each span of a message.
func spansOf(message *tracepb.TracesData, write identifierWriter) []Span {
	var spans []Span

	for _, resource := range message.GetResourceSpans() {
		for _, scope := range resource.GetScopeSpans() {
			spans = append(spans, spansOfScope(scope, write)...)
		}
	}

	return spans
}

func spansOfScope(scope *tracepb.ScopeSpans, write identifierWriter) []Span {
	spans := make([]Span, 0, len(scope.GetSpans()))

	for _, sent := range scope.GetSpans() {
		attributes := make([]string, 0, len(sent.GetAttributes()))
		for _, one := range sent.GetAttributes() {
			attributes = append(attributes, one.GetKey())
		}

		spans = append(spans, Span{
			Trace: write(sent.GetTraceId()), ID: write(sent.GetSpanId()), Parent: write(sent.GetParentSpanId()),
			Name: sent.GetName(), Kind: sent.GetKind(),
			Start: sent.GetStartTimeUnixNano(), End: sent.GetEndTimeUnixNano(),
			Attributes: attributes,
		})
	}

	return spans
}
