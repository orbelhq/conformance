package otlp

import (
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
	"sync"

	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

const (
	tracesPath = "/v1/traces"
	// biggestMessage is the limit that OpenTelemetry gives for one request.
	biggestMessage = 64 << 20
)

// Receiver is a service that keeps the spans that it receives.
type Receiver struct {
	mutex    sync.Mutex
	text     strings.Builder
	spans    []Span
	refusals error
}

// ServeHTTP accepts every message that is right.
func (r *Receiver) ServeHTTP(answer http.ResponseWriter, request *http.Request) {
	spans, text, err := readMessage(request)

	r.mutex.Lock()
	defer r.mutex.Unlock()

	if err != nil {
		r.refusals = errors.Join(r.refusals, err)

		answer.WriteHeader(http.StatusBadRequest)

		return
	}

	r.text.WriteString(text)
	r.spans = append(r.spans, spans...)

	// An empty answer is a right one in protobuf. In JSON, it is an empty object.
	answer.Header().Set("Content-Type", request.Header.Get("Content-Type"))

	if strings.HasPrefix(request.Header.Get("Content-Type"), "application/json") {
		_, err = io.WriteString(answer, "{}")
		r.refusals = errors.Join(r.refusals, err)
	}
}

// SpansOf gives the spans of a trace that arrived, or says why something was refused.
func (r *Receiver) SpansOf(trace string) ([]Span, error) {
	r.mutex.Lock()
	defer r.mutex.Unlock()

	var found []Span

	for _, span := range r.spans {
		if span.Trace == trace {
			found = append(found, span)
		}
	}

	return found, r.refusals
}

// Text gives all that was sent: the headers and the messages.
func (r *Receiver) Text() string {
	r.mutex.Lock()
	defer r.mutex.Unlock()

	return r.text.String()
}

func readMessage(request *http.Request) ([]Span, string, error) {
	if request.Method != http.MethodPost || request.URL.Path != tracesPath {
		return nil, "", fmt.Errorf("%s %s is not the address of the traces", request.Method, request.URL.Path)
	}

	content, err := readBody(request)
	if err != nil {
		return nil, "", err
	}

	format, _, err := mime.ParseMediaType(request.Header.Get("Content-Type"))
	if err != nil {
		return nil, "", err
	}

	var message tracepb.TracesData

	write := identifierFromProtobuf

	switch format {
	case "application/x-protobuf":
		err = proto.Unmarshal(content, &message)
	case "application/json":
		write = identifierFromJSON
		err = protojson.UnmarshalOptions{DiscardUnknown: true}.Unmarshal(content, &message)
	default:
		err = fmt.Errorf("%s is not a type of OTLP", format)
	}

	return spansOf(&message, write), fmt.Sprintln(request.Header) + string(content), err
}

func readBody(request *http.Request) ([]byte, error) {
	body := io.Reader(request.Body)

	switch encoding := request.Header.Get("Content-Encoding"); encoding {
	case "":
	case "gzip":
		unzipped, err := gzip.NewReader(request.Body)
		if err != nil {
			return nil, err
		}

		body = unzipped
	default:
		return nil, fmt.Errorf("OTLP does not know the encoding %s", encoding)
	}

	content, err := io.ReadAll(io.LimitReader(body, biggestMessage+1))
	if err == nil && len(content) > biggestMessage {
		err = fmt.Errorf("a message is bigger than %d bytes", biggestMessage)
	}

	return content, err
}
