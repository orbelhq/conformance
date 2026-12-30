package sentry_test

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/orbelhq/conformance/sentry"
)

const envelope = `{"event_id":"9ec79c33ec9942ab8353589fcb2e04dc"}
{"type":"session"}
{"started":"2026-12-30T08:00:00Z"}
{"type":"attachment","length":12}
two
lines
ab
{"type":"event","length":82}
{"exception":{"values":[{"type":"A","value":"full"},{"type":"B","value":"late"}]}}
`

// eventWith is an envelope that holds this event alone.
func eventWith(fields string) string {
	return "{}\n{\"type\":\"event\"}\n{" + fields + "}\n"
}

func newReport(t *testing.T, body io.Reader) *http.Request {
	t.Helper()

	report := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/42/envelope/", body)
	report.Header.Set("X-Sentry-Auth", "Sentry sentry_version=7, sentry_key="+publicKey(t))

	return report
}

func publicKey(t *testing.T) string {
	t.Helper()

	address, err := url.Parse(sentry.DSN("localhost"))
	if err != nil {
		t.Fatal(err)
	}

	return address.User.Username()
}

func compress(t *testing.T, writer io.WriteCloser) {
	t.Helper()

	if _, err := io.WriteString(writer, envelope); err != nil {
		t.Fatal(err)
	}

	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
}

// receive gives the only failure of a report.
func receive(t *testing.T, report *http.Request) sentry.Failure {
	t.Helper()

	var receiver sentry.Receiver

	receiver.ServeHTTP(httptest.NewRecorder(), report)

	reports, err := receiver.Reports()
	if err != nil || len(reports) != 1 || len(reports[0].Failures) != 1 {
		t.Fatalf("%d reports were read: %v", len(reports), err)
	}

	return reports[0].Failures[0]
}

func TestReadsTheFailureOfAnEnvelope(t *testing.T) {
	t.Parallel()

	var zipped, deflated bytes.Buffer

	compress(t, gzip.NewWriter(&zipped))
	compress(t, zlib.NewWriter(&deflated))

	for encoding, body := range map[string]io.Reader{
		"": strings.NewReader(envelope), "gzip": &zipped, "deflate": &deflated,
	} {
		report := newReport(t, body)
		report.Header.Set("Content-Encoding", encoding)

		failure := receive(t, report)
		if !failure.Mentions("full") || !failure.Mentions("late") || failure.Mentions("lines") {
			t.Errorf("%q: the failure is %v", encoding, failure)
		}
	}
}

func TestReadsAListOfExceptions(t *testing.T) {
	t.Parallel()

	failure := receive(t, newReport(t, strings.NewReader(eventWith(`"exception":[{"value":"late: full"}]`))))
	if !failure.Mentions("full") {
		t.Errorf("the failure is %v", failure)
	}
}

func TestFindsASession(t *testing.T) {
	t.Parallel()

	for sent, expected := range map[string]bool{envelope: true, eventWith(""): false} {
		var receiver sentry.Receiver

		receiver.ServeHTTP(httptest.NewRecorder(), newReport(t, strings.NewReader(sent)))

		reports, err := receiver.Reports()
		if err != nil || len(reports) != 1 || reports[0].HoldsSession() != expected {
			t.Errorf("the reports are %v: %v", reports, err)
		}
	}
}

func TestNamesTheForbiddenFields(t *testing.T) {
	t.Parallel()

	for fields, expected := range map[string][]string{
		`"user":{"ip_address":"{{auto}}"}`:                  {"user.ip_address"},
		`"request":{"headers":{"Host":"a"},"cookies":null}`: {"request.headers"},
		`"request":{"headers":[],"cookies":"a=b"}`:          {"request.cookies"},
		`"request":{"url":"/v1/a","data":{"a":1}}`:          {"request.data"},
		`"request":{"env":{"REMOTE_ADDR":"127.0.0.1"}}`:     {"request.env.REMOTE_ADDR"},
		`"server_name":"shop-1"`:                            {"server_name"},
		`"modules":{"orbel/framework":"4.0.0"}`:             {"modules"},
		`"sdk":{"settings":{"infer_ip": "auto"}}`:           {"sdk.settings.infer_ip"},
		`"sdk":{"settings":{"infer_ip":"never"}}`:           nil,
	} {
		found := receive(t, newReport(t, strings.NewReader(eventWith(fields)))).ForbiddenFields()
		if !slices.Equal(found, expected) {
			t.Errorf("%s: the private fields are %q, expected %q", fields, found, expected)
		}
	}
}

func TestReadsTheKeyWhereverItIs(t *testing.T) {
	t.Parallel()

	inAddress := newReport(t, strings.NewReader(envelope))
	inAddress.URL.RawQuery = "sentry_key=" + publicKey(t)

	inEnvelope := newReport(t, strings.NewReader(
		`{"dsn":"http:\/\/`+publicKey(t)+`@localhost\/42"}`+strings.TrimPrefix(eventWith(""), "{}"),
	))

	for _, report := range []*http.Request{inAddress, inEnvelope} {
		report.Header.Del("X-Sentry-Auth")
		receive(t, report)
	}
}

func TestRefusesAReportThatIsWrong(t *testing.T) {
	t.Parallel()

	withoutKey := newReport(t, strings.NewReader(envelope))
	withoutKey.Header.Del("X-Sentry-Auth")

	unknownEncoding := newReport(t, strings.NewReader(envelope))
	unknownEncoding.Header.Set("Content-Encoding", "br")

	for name, report := range map[string]*http.Request{
		"no key":              withoutKey,
		"unknown encoding":    unknownEncoding,
		"a length too big":    newReport(t, strings.NewReader(strings.Replace(envelope, `:82}`, `:800}`, 1))),
		"an item without end": newReport(t, strings.NewReader("{}\n{\"type\":")),
		"an event in words":   newReport(t, strings.NewReader("{}\n{\"type\":\"event\"}\nbroken\n")),
		"an event too big":    newReport(t, strings.NewReader(eventWith(strings.Repeat(" ", 1<<20)))),
	} {
		var receiver sentry.Receiver

		answer := httptest.NewRecorder()
		receiver.ServeHTTP(answer, report)

		if _, err := receiver.Reports(); err == nil || answer.Code != http.StatusBadRequest {
			t.Errorf("%s: accepted", name)
		}
	}
}
