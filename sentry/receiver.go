package sentry

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
)

const (
	// PublicKey is the part of the address that no log may hold.
	PublicKey    = "9f2c1b7ad0e34c5f8a6b"
	envelopePath = "/api/42/envelope/"
	// biggestReport is the limit that Sentry gives for one event.
	biggestReport = 1 << 20
)

// DSN is the setting SENTRY_DSN for the service that answers on this host.
func DSN(host string) string {
	return "http://" + PublicKey + "@" + host + "/42"
}

// Report is one request that a program sent.
type Report struct {
	// Text is all that was sent: the address, the headers, then the body.
	Text     string
	Failures []Failure
	// Others are the types of what is not a failure, such as `session`.
	Others []string
}

// HoldsSession is true for a report that counts the requests: the libraries of Sentry add it by themselves.
func (r Report) HoldsSession() bool {
	return slices.Contains(r.Others, "session") || slices.Contains(r.Others, "sessions")
}

// Count gives the number of failures that mention this message. Every failure mentions an empty one.
func (r Report) Count(message string) int {
	count := 0

	for _, failure := range r.Failures {
		if message == "" || failure.Mentions(message) {
			count++
		}
	}

	return count
}

// Receiver is a service that keeps what it receives.
type Receiver struct {
	mutex    sync.Mutex
	reports  []Report
	refusals error
}

// ServeHTTP accepts every report that is right.
func (r *Receiver) ServeHTTP(answer http.ResponseWriter, request *http.Request) {
	report, err := readReport(request)

	r.mutex.Lock()
	defer r.mutex.Unlock()

	if err != nil {
		r.refusals = errors.Join(r.refusals, err)

		answer.WriteHeader(http.StatusBadRequest)

		return
	}

	r.reports = append(r.reports, report)
}

// Reports gives all that arrived, or says why something was refused.
func (r *Receiver) Reports() ([]Report, error) {
	r.mutex.Lock()
	defer r.mutex.Unlock()

	return append([]Report{}, r.reports...), r.refusals
}

func readReport(request *http.Request) (Report, error) {
	if request.Method != http.MethodPost || request.URL.Path != envelopePath {
		return Report{}, fmt.Errorf("%s %s is not an envelope of Sentry", request.Method, request.URL.Path)
	}

	body, err := decompressed(request)
	if err != nil {
		return Report{}, err
	}

	content, err := io.ReadAll(io.LimitReader(body, biggestReport+1))
	if err != nil {
		return Report{}, err
	}

	if len(content) > biggestReport {
		return Report{}, fmt.Errorf("a report is bigger than %d bytes", biggestReport)
	}

	if !hasKey(request, content) {
		return Report{}, errors.New("the key of SENTRY_DSN is not in the report")
	}

	failures, others, err := parseEnvelope(content)

	return Report{fmt.Sprintln(request.URL, request.Header) + string(content), failures, others}, err
}

func decompressed(request *http.Request) (io.Reader, error) {
	switch encoding := request.Header.Get("Content-Encoding"); encoding {
	case "":
		return request.Body, nil
	case "gzip":
		return gzip.NewReader(request.Body)
	case "deflate":
		return zlib.NewReader(request.Body)
	default:
		return nil, fmt.Errorf("the encoding %s is not read here", encoding)
	}
}

// hasKey looks at the three places that Sentry reads: a header, the address, and the first line of the envelope.
func hasKey(request *http.Request, envelope []byte) bool {
	var header struct {
		DSN string `json:"dsn"`
	}

	first, _, _ := bytes.Cut(envelope, []byte("\n"))
	isRead := json.Unmarshal(first, &header) == nil
	service, err := url.Parse(header.DSN)

	return strings.Contains(request.Header.Get("X-Sentry-Auth"), "sentry_key="+PublicKey) ||
		request.URL.Query().Get("sentry_key") == PublicKey ||
		isRead && err == nil && service.User.Username() == PublicKey
}
