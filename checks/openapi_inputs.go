package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/orbelhq/conformance/openapi"
)

// openAPIInputs checks that the document says what the core accepts and refuses.
func openAPIInputs() []Check {
	return []Check{
		{Says: "says in OpenAPI each limit of the body of a request, including those of the core",
			Rules: []string{"H11", "H17"}, Step: 12, Run: onDocumentedServer(describesBodies)},
		{Says: "says in OpenAPI the limits, the choices and the default value of what an address receives",
			Rules: []string{"H11", "H5"}, Step: 12, Run: onDocumentedServer(describesParameters)},
		{Says: "writes in OpenAPI a value of one field at its place, a default value and an example",
			Rules: []string{"H11"}, Step: 12, Run: onDocumentedServer(describesFields)},
	}
}

// describedValues are texts of JSON that a schema must accept, and others that it must refuse.
type describedValues struct {
	accepted, refused []string
}

func (v describedValues) agreeWith(place string, schema openapi.Part) error {
	var failures []error

	for _, value := range v.accepted {
		if err := schema.Refusal(value); err != nil {
			failures = append(failures, fmt.Errorf("in OpenAPI, %s refuses %.200s: %w", place, value, err))
		}
	}

	for _, value := range v.refused {
		if schema.Refusal(value) == nil {
			failures = append(failures, fmt.Errorf("in OpenAPI, %s accepts %.200s", place, value))
		}
	}

	return errors.Join(failures...)
}

// longestList is how many elements a list has at most, when nothing says another number.
const longestList = 1_000

func describesBodies(_ context.Context, server documentedServer) error {
	var failures []error

	for path, values := range map[string]describedValues{
		visits: describedVisits(), noteCounts: describedNoteCounts(), parcels: describedParcels(),
		measurements: {accepted: []string{`{"kilograms":"1.25"}`}, refused: []string{`{"kilograms":1.25}`, `{}`}},
	} {
		body := server.document.Operation(http.MethodPost, path).In("requestBody")
		failures = append(failures, values.agreeWith("the body of "+path, jsonBody(body)))
	}

	return errors.Join(failures...)
}

func describedVisits() describedValues {
	const startsAt = `"startsAt":"2027-01-05T09:00:00Z"`

	visit := func(more ...string) string {
		return objectOf(append(more, startsAt, `"phones":["+33612345678"]`)...)
	}

	return describedValues{
		accepted: []string{
			visit(), visit(field("note", "a")), visit(field("note", strings.Repeat("é", 20))),
			visit(`"guests":1`), visit(`"guests":50`), objectOf(startsAt, manyPhones(longestList)),
		},
		refused: []string{
			visit(field("note", "")), visit(field("note", strings.Repeat("a", 21))), visit(`"guests":0`),
			visit(`"guests":51`), visit(field("guests", "2")), visit(`"colour":"blue"`), objectOf(startsAt),
			objectOf(startsAt, manyPhones(longestList+1)),
		},
	}
}

func manyPhones(count int) string {
	return `"phones":[` + strings.TrimSuffix(strings.Repeat(`"+33612345678",`, count), ",") + "]"
}

func describedNoteCounts() describedValues {
	const longest = 10_000

	title := field("title", strings.Repeat("a", longest))

	return describedValues{
		accepted: []string{objectOf(title), objectOf(title, field("text", strings.Repeat("a", longest+1)))},
		refused:  []string{objectOf(field("title", strings.Repeat("a", longest+1)))},
	}
}

func describedParcels() describedValues {
	return describedValues{
		accepted: []string{
			parcelBody(field("label", "Books")),
			parcelBody(field("label", "Books"), `"insurance":{"amount":2500,"currency":"EUR"}`, `"floor":3`),
		},
		refused: []string{
			parcelBody(field("label", "Books"), `"insurance":{"amount":2500,"currency":"EUR","colour":"blue"}`),
			parcelBody(field("label", "Books"), `"lines":[{"item":"book","quantity":2,"colour":"blue"}]`),
			parcelBody(field("label", "Books"), `"priority":1001`),
		},
	}
}

func describesParameters(_ context.Context, server documentedServer) error {
	list := server.document.Operation(http.MethodGet, parcels)

	failures := []error{
		isWritten("the default sort", list.Parameter("query", "sort").In("schema", "default"), `"-registeredAt"`),
		isWritten("the default limit", list.Parameter("query", "limit").In("schema", "default"), "20"),
		isWritten("sender, required", list.Parameter("query", "sender").In("required"), "true"),
	}

	for name, values := range map[string]describedValues{
		"sort":   {accepted: []string{`"label"`, `"-priority"`}, refused: []string{`"grams"`, `"-label"`}},
		"status": {accepted: []string{`"open"`, `"closed"`}, refused: []string{`"lost"`}},
		"limit":  {accepted: []string{"1", "100"}, refused: []string{"0", "101"}},
	} {
		failures = append(failures, values.agreeWith(name, list.Parameter("query", name).In("schema")))
	}

	country := server.document.Operation(http.MethodGet, countryRoute)
	guests := describedValues{accepted: []string{"1", "50"}, refused: []string{"0", "51"}}

	return errors.Join(
		append(failures,
			isWritten("countryCode, required", country.Parameter("path", "countryCode").In("required"), "true"),
			guests.agreeWith("guests", country.Parameter("query", "guests").In("schema")),
		)...,
	)
}

func describesFields(_ context.Context, server documentedServer) error {
	fieldsOf := func(path string) openapi.Part {
		return jsonBody(server.document.Operation(http.MethodPost, path).In("requestBody")).In("properties")
	}

	visit, parcel := fieldsOf(visits), fieldsOf(parcels)
	failures := []error{
		isWritten("the default of guests", visit.In("guests", "default"), "1"),
	}

	// `example` is the word of OpenAPI 3.0. The version 3.1 still accepts it, and prefers the list of JSON Schema.
	if note := visit.In("note").JSON(); !strings.Contains(note, `"Near the window"`) {
		failures = append(failures, fmt.Errorf("in OpenAPI, note has no example: %s", note))
	}

	for name, one := range map[string]openapi.Part{
		"email": visit.In("email"), "trackingNumber": parcel.In("trackingNumber"), "floor": parcel.In("floor"),
	} {
		if !one.IsThere() || one.Reference() != "" {
			failures = append(failures, fmt.Errorf("in OpenAPI, %s is %s, expected its schema in place", name, one.JSON()))
		}
	}

	return errors.Join(failures...)
}
