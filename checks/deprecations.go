package checks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

// deprecation is what a route of the witness says of its end. The days are in UTC.
type deprecation struct {
	address      string
	since, until string
}

func deprecatedAddresses() []deprecation {
	return []deprecation{
		{"/v1/deprecated-countries/", "2026-01-15", "2026-06-30"},
		{"/v1/soon-deprecated-countries/", "2098-01-15", "2099-06-30"},
	}
}

const deprecationGuide = "https://example.com/countries-guide"

func deprecations() []Check {
	return []Check{
		// The date turns nothing off by itself: H15 says it, and the common tests do not have this rule.
		{Says: "announces the end of an address with Deprecation, Sunset and Link, and still answers after it",
			Rules: []string{"H14"}, Step: 10, Run: onServer(nil, announcesDeprecations)},
		{Says: "marks an address that ends as deprecated in OpenAPI",
			Rules: []string{"H14"}, Step: 12,
			Run: onNewSQLiteServer(program.Settings{"OPENAPI": "public"}, marksDeprecationsInOpenAPI)},
	}
}

func announcesDeprecations(ctx context.Context, server *program.Server) error {
	client := api.Client{Address: server.Address}

	country := client.Get(ctx, countries+"FR")
	if err := country.Is(http.StatusOK); err != nil {
		return err
	}

	failures := []error{announcesNoEnd(country)}

	for _, one := range deprecatedAddresses() {
		failures = append(failures, one.isAnnounced(client.Get(ctx, one.address+"FR"), country.Body))
	}

	return errors.Join(failures...)
}

func announcesNoEnd(answer api.Answer) error {
	for _, name := range []string{"Deprecation", "Sunset"} {
		if len(answer.Headers.Values(name)) > 0 {
			return answer.Wrong("%s is there, and this address does not end", name)
		}
	}

	if slices.ContainsFunc(answer.Links(), saysTheEnd) {
		return answer.Wrong("Link tells the end of an address that does not end")
	}

	return nil
}

func (d deprecation) isAnnounced(answer api.Answer, body string) error {
	if err := answer.Is(http.StatusOK); err != nil {
		return err
	}

	if answer.Body != body {
		return answer.Wrong("the body is not the one of the address that does not end, %s", body)
	}

	return errors.Join(d.hasDeprecation(answer), d.hasSunset(answer), linksToGuide(answer))
}

// hasDeprecation reads the structured date of RFC 9745, such as @1688169599.
func (d deprecation) hasDeprecation(answer api.Answer) error {
	values := answer.Headers.Values("Deprecation")
	seconds, isStructured := strings.CutPrefix(strings.Join(values, ", "), "@")

	since, err := strconv.ParseInt(seconds, 10, 64)
	if err != nil || !isStructured || strings.HasPrefix(seconds, "+") || dayOf(time.Unix(since, 0)) != d.since {
		return answer.Wrong("Deprecation is %q, expected the seconds of %s after @", values, d.since)
	}

	return nil
}

// hasSunset accepts the midnight that ends the day too: the rule does not say if this day is included.
func (d deprecation) hasSunset(answer api.Answer) error {
	values := answer.Headers.Values("Sunset")
	sunset := strings.Join(values, ", ")

	// Parse accepts more than the date of HTTP that RFC 8594 asks for.
	until, err := time.Parse(http.TimeFormat, sunset)
	if err != nil || until.Format(http.TimeFormat) != sunset {
		return answer.Wrong("Sunset is %q, expected a date as HTTP writes it", values)
	}

	if dayOf(until) != d.until && dayOf(until.Add(-time.Second)) != d.until {
		return answer.Wrong("Sunset is %q, expected %s", values, d.until)
	}

	return nil
}

func dayOf(moment time.Time) string {
	return moment.UTC().Format(time.DateOnly)
}

func linksToGuide(answer api.Answer) error {
	isGuide := func(link api.Link) bool { return link.Target == deprecationGuide && saysTheEnd(link) }
	if !slices.ContainsFunc(answer.Links(), isGuide) {
		return answer.Wrong("Link is %q, expected %s with the relation deprecation or sunset",
			answer.Headers.Values("Link"), deprecationGuide)
	}

	return nil
}

// saysTheEnd accepts the relations of both RFCs: the rule does not say which one.
func saysTheEnd(link api.Link) bool {
	return slices.Contains(link.Relations, "deprecation") || slices.Contains(link.Relations, "sunset")
}

func marksDeprecationsInOpenAPI(ctx context.Context, server *program.Server) error {
	// An extension beside the paths can hold anything.
	var document struct {
		Paths map[string]json.RawMessage `json:"paths"`
	}

	answer := api.Client{Address: server.Address}.Get(ctx, "/openapi.json")
	if err := answer.Read(http.StatusOK, &document); err != nil {
		return err
	}

	expected := map[string]string{countries: "false"}
	for _, one := range deprecatedAddresses() {
		expected[one.address] = "true"
	}

	var failures []error

	for address, value := range expected {
		path := address + "{countryCode}"
		if written := deprecatedOf(document.Paths[path]); written != value {
			failures = append(failures, fmt.Errorf("in OpenAPI, deprecated is %s for GET %s, expected %s", written, path, value))
		}
	}

	return errors.Join(failures...)
}

// deprecatedOf reads the GET of a path. An absent deprecated is false, as OpenAPI says.
func deprecatedOf(path json.RawMessage) string {
	var operations struct {
		Get *struct {
			Deprecated bool `json:"deprecated"`
		} `json:"get"`
	}

	if err := json.Unmarshal(path, &operations); err != nil || operations.Get == nil {
		return "not described"
	}

	return strconv.FormatBool(operations.Get.Deprecated)
}
