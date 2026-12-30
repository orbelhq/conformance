package metrics_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/orbelhq/conformance/metrics"
)

const rightPage = `# HELP requests_total How many requests came.
# TYPE requests_total counter
requests_total{method="GET",route="/v1/a \"b\" \\ {c}"} 3
requests_total{method="POST",route="/v1/a",} 1e+06 1395066363000

latency_bucket{le="+Inf"} +Inf
 memory_bytes 12.5 
spaced_total { a = "1" , b="2" } 4
ambiguous{x="1 y:2"} 1
ambiguous{x="1",y="2"} 1
`

func read(t *testing.T, format, body string) (metrics.Page, error) {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(answer http.ResponseWriter, _ *http.Request) {
		answer.Header().Set("Content-Type", format)

		if _, err := io.WriteString(answer, body); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(server.Close)

	return metrics.Read(t.Context(), strings.TrimPrefix(server.URL, "http://"))
}

func TestReadsTheTextFormatOfPrometheus(t *testing.T) {
	t.Parallel()

	page, err := read(t, "text/plain; version=0.0.4; charset=utf-8", rightPage)
	if err != nil {
		t.Fatal(err)
	}

	for name, err := range map[string]error{
		"escaped label": page.Is(3, "requests_total", metrics.Labels{"route": `/v1/a "b" \ {c}`}),
		"exponent":      page.Is(1e6, "requests_total", metrics.Labels{"method": "POST"}),
		"blanks":        page.Is(4, "spaced_total", metrics.Labels{"a": "1", "b": "2"}),
		"only labels":   page.HasOnlyLabels("requests_total", "route", "method"),
		"no label":      page.Is(12.5, "memory_bytes", nil),
		"hidden text":   page.HidesFromLabels("ada@example.com"),
	} {
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}

	if page.Is(3, "requests_total", nil) == nil {
		t.Error("two series were taken for one")
	}

	if page.HasOnlyLabels("requests_total", "method") == nil {
		t.Error("one label too many was accepted")
	}

	if page.HidesFromLabels("/v1/a") == nil {
		t.Error("a text of a label was not seen")
	}
}

func TestRefusesAnotherFormat(t *testing.T) {
	t.Parallel()

	if _, err := read(t, "application/json", rightPage); err == nil {
		t.Error("another type was accepted")
	}

	for name, body := range map[string]string{
		"no end":              "memory_bytes 1",
		"no value":            "memory_bytes\n",
		"a value in words":    "memory_bytes many\n",
		"a label with no end": "requests_total{method=\"GET} 1\n",
		"a label twice":       "requests_total{a=\"1\",a=\"2\"} 1\n",
		"JSON":                "{\"memory\":1}\n",
		"the same line twice": "memory_bytes 1\nmemory_bytes 2\n",
		"the same labels in another order": "requests_total{a=\"1\",b=\"2\"} 1\n" +
			"requests_total{b=\"2\",a=\"1\"} 1\n",
	} {
		if _, err := read(t, "text/plain; version=0.0.4", body); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
