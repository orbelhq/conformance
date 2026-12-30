package otlp_test

import (
	"bytes"
	"compress/gzip"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"

	"github.com/orbelhq/conformance/otlp"
)

const (
	trace    = "5b8efff798038103d269b633813fc60c"
	span     = "eee19b7ec3c1b174"
	parent   = "eee19b7ec3c1b173"
	protobuf = "application/x-protobuf"

	inJSON = `{"resourceSpans":[{"scopeSpans":[{"spans":[{"traceId":"` + trace + `","spanId":"` + span + `",` +
		`"parentSpanId":"` + parent + `","name":"GET /v1/a","kind":2,"startTimeUnixNano":"1544712660000000000",` +
		`"endTimeUnixNano":"1544712661000000000","attributes":[{"key":"http.route","value":{"stringValue":"/v1/a"}}],` +
		`"droppedNothing":0}]}]}]}`
)

// inProtobuf gives the same message as the JSON one.
func inProtobuf(t *testing.T) []byte {
	t.Helper()

	identifiers := make([][]byte, 0, 3)

	for _, text := range []string{trace, span, parent} {
		identifier, err := hex.DecodeString(text)
		if err != nil {
			t.Fatal(err)
		}

		identifiers = append(identifiers, identifier)
	}

	message, err := proto.Marshal(&tracepb.TracesData{ResourceSpans: []*tracepb.ResourceSpans{{
		ScopeSpans: []*tracepb.ScopeSpans{{Spans: []*tracepb.Span{{
			TraceId: identifiers[0], SpanId: identifiers[1], ParentSpanId: identifiers[2],
			Name: "GET /v1/a", Kind: tracepb.Span_SPAN_KIND_SERVER,
			StartTimeUnixNano: 1544712660000000000, EndTimeUnixNano: 1544712661000000000,
			Attributes: []*commonpb.KeyValue{{
				Key: "http.route", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "/v1/a"}},
			}},
		}}}},
	}}})
	if err != nil {
		t.Fatal(err)
	}

	return message
}

func newMessage(t *testing.T, format string, body []byte) *http.Request {
	t.Helper()

	message := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/traces", bytes.NewReader(body))
	message.Header.Set("Content-Type", format)

	return message
}

func zipped(t *testing.T) *http.Request {
	t.Helper()

	var body bytes.Buffer

	writer := gzip.NewWriter(&body)
	if _, err := writer.Write(inProtobuf(t)); err != nil {
		t.Fatal(err)
	}

	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	message := newMessage(t, protobuf, body.Bytes())
	message.Header.Set("Content-Encoding", "gzip")

	return message
}

func TestReadsASpanInTheFormsOfTheProtocol(t *testing.T) {
	t.Parallel()

	expected := otlp.Span{
		Trace: trace, ID: span, Parent: parent, Name: "GET /v1/a", Kind: otlp.Server,
		Start: 1544712660000000000, End: 1544712661000000000, Attributes: []string{"http.route"},
	}

	for name, message := range map[string]*http.Request{
		"protobuf": newMessage(t, protobuf, inProtobuf(t)),
		"JSON":     newMessage(t, "application/json; charset=utf-8", []byte(inJSON)),
		"capitals": newMessage(t, "application/json", []byte(strings.ReplaceAll(inJSON, trace, strings.ToUpper(trace)))),
		"gzip":     zipped(t),
	} {
		var receiver otlp.Receiver

		receiver.ServeHTTP(httptest.NewRecorder(), message)

		spans, err := receiver.SpansOf(trace)
		if err != nil || !reflect.DeepEqual(spans, []otlp.Span{expected}) {
			t.Errorf("%s: the spans are %v: %v", name, spans, err)
		}

		if !strings.Contains(receiver.Text(), "http.route") {
			t.Errorf("%s: the text of the message is lost", name)
		}
	}
}

func TestFindsAnAttributeByItsName(t *testing.T) {
	t.Parallel()

	one := otlp.Span{Attributes: []string{"http.route"}}
	if !one.Has("http.route") || one.Has("url.path") {
		t.Errorf("the attributes are %v", one.Attributes)
	}
}

func TestRefusesWhatIsNotATrace(t *testing.T) {
	t.Parallel()

	elsewhere := newMessage(t, protobuf, inProtobuf(t))
	elsewhere.URL.Path = "/v1/logs"

	unknownEncoding := newMessage(t, protobuf, inProtobuf(t))
	unknownEncoding.Header.Set("Content-Encoding", "br")

	for name, message := range map[string]*http.Request{
		"another address":  elsewhere,
		"another encoding": unknownEncoding,
		"another type":     newMessage(t, "text/plain", []byte(inJSON)),
		"no type":          newMessage(t, "", []byte(inJSON)),
		"broken protobuf":  newMessage(t, protobuf, []byte("trace")),
		"broken JSON":      newMessage(t, "application/json", []byte(inJSON[1:])),
	} {
		var receiver otlp.Receiver

		answer := httptest.NewRecorder()
		receiver.ServeHTTP(answer, message)

		if _, err := receiver.SpansOf(trace); err == nil || answer.Code != http.StatusBadRequest {
			t.Errorf("%s: accepted", name)
		}
	}
}
