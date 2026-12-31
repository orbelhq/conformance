package checks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/openapi"
	"github.com/orbelhq/conformance/program"
)

// openAPIAnswers compares the real answers of the core with its document.
func openAPIAnswers() []Check {
	return []Check{
		{Says: "describes in OpenAPI each field of its answers as always there, and lets others come later",
			Rules: []string{"H11"}, Step: 12, Run: onDocumentedServer(describesAnswers)},
		{Says: "describes every refusal in OpenAPI with the same schema, which its refusals follow",
			Rules: []string{"H11", "H8"}, Step: 12, Run: onDocumentedServer(describesRefusals)},
		{Says: "says in OpenAPI each limit of the calls to an address, and what it counts",
			Rules: []string{"H11", "H22"}, Step: 12, Run: onSQLiteProject(withDocument(
				program.Settings{"REQUESTS_PER_MINUTE": "500"}, describesCallLimits))},
	}
}

func describesAnswers(ctx context.Context, server documentedServer) error {
	address, _, err := register(ctx, server.client, `"insurance":{"amount":2500,"currency":"EUR"}`,
		`"lines":[{"item":"book","quantity":2}]`)
	if err != nil {
		return err
	}

	visit := `{"startsAt":"2027-01-05T09:00:00Z","phones":["+33612345678"]}`

	return errors.Join(
		server.describes(http.MethodPost+" "+visits, server.client.Post(ctx, visits, visit)),
		server.describes(http.MethodPost+" "+measurements, server.client.Post(ctx, measurements, `{"kilograms":"1.25"}`)),
		server.describes(http.MethodGet+" "+parcelRoute, server.client.Get(ctx, address)),
		server.describes(http.MethodGet+" "+parcels, server.client.Get(ctx, parcels+"?sender=Ada")),
	)
}

// describes compares an answer with what the document says of the operation, then without each of its fields.
func (s documentedServer) describes(operation string, answer api.Answer) error {
	if err := answer.Failure(); err != nil {
		return err
	}

	schema := jsonBody(s.operation(operation).In("responses", fmt.Sprint(answer.Status)))

	if err := schema.Refusal(answer.Body); err != nil {
		return fmt.Errorf("the answer of %s does not follow OpenAPI: %w: %.400s", operation, err, answer.Body)
	}

	var body any
	if err := json.Unmarshal([]byte(answer.Body), &body); err != nil {
		return err
	}

	return changedAnswer{operation, schema, body}.checkEveryObject(body)
}

// changedAnswer is an answer of the core that the check changes, one field after the other.
type changedAnswer struct {
	operation string
	schema    openapi.Part
	body      any
}

func (a changedAnswer) checkEveryObject(inside any) error {
	var failures []error

	switch value := inside.(type) {
	case []any:
		for _, item := range value {
			failures = append(failures, a.checkEveryObject(item))
		}
	case map[string]any:
		failures = append(failures, a.checkObject(value))
		for _, one := range value {
			failures = append(failures, a.checkEveryObject(one))
		}
	}

	return errors.Join(failures...)
}

// checkObject changes this object, which is a part of the answer, and gives it back as it was.
func (a changedAnswer) checkObject(object map[string]any) error {
	const newField = "addedLater"

	object[newField] = true
	failures := []error{a.follows()}
	delete(object, newField)

	for _, name := range slices.Sorted(maps.Keys(object)) {
		value := object[name]
		delete(object, name)

		if a.follows() == nil {
			failures = append(failures, fmt.Errorf("in OpenAPI, %s can answer without %s", a.operation, name))
		}

		object[name] = value
	}

	return errors.Join(failures...)
}

func (a changedAnswer) follows() error {
	written, err := json.Marshal(a.body)
	if err != nil {
		return err
	}

	if err := a.schema.Refusal(string(written)); err != nil {
		return fmt.Errorf("in OpenAPI, %s refuses a new field: %w", a.operation, err)
	}

	return nil
}

const problemJSON = "application/problem+json"

func describesRefusals(ctx context.Context, server documentedServer) error {
	failures := []error{}

	for _, operation := range server.operations() {
		refusal := server.operation(operation).In("responses", "default", "content", problemJSON, "schema")
		if err := isReference(refusal, "Problem"); err != nil {
			failures = append(failures, fmt.Errorf("the refusals of %s: %w", operation, err))
		}
	}

	schema := server.document.In("components", "schemas", "Problem")
	if schema.Refusal("{}") == nil {
		failures = append(failures, errors.New("in OpenAPI, a refusal can say nothing"))
	}

	for _, answer := range []api.Answer{
		server.client.Get(ctx, countries+"fr"), server.client.Get(ctx, countries+"ZZ"), server.client.Post(ctx, visits, "{"),
	} {
		if err := schema.Refusal(answer.Body); err != nil {
			failures = append(failures, answer.Wrong("this refusal does not follow OpenAPI: %v", err))
		}
	}

	return errors.Join(failures...)
}

func describesCallLimits(_ context.Context, server documentedServer) error {
	const forEveryCaller = "500 per minute per caller"

	var failures []error

	for path, limits := range map[string][]string{
		visits: {forEveryCaller}, exports: {forEveryCaller, "3 per hour per caller"},
		invitations: {forEveryCaller, "3 per hour per contact"}, guesses: {forEveryCaller, "3 per hour per contact", " ip"},
	} {
		refusal := server.document.Operation(http.MethodPost, path).In("responses", "429")
		if !refusal.In("headers", "Retry-After").IsThere() {
			failures = append(failures, fmt.Errorf("in OpenAPI, the 429 of %s has no Retry-After", path))
		}

		if err := isReference(refusal.In("content", problemJSON, "schema"), "Problem"); err != nil {
			failures = append(failures, fmt.Errorf("the 429 of %s: %w", path, err))
		}

		said := refusal.In("description").Text()
		if !slices.ContainsFunc(limits, func(limit string) bool { return !strings.Contains(said, limit) }) {
			continue
		}

		failures = append(failures, fmt.Errorf("in OpenAPI, the 429 of %s says %q, expected %q in it", path, said, limits))
	}

	return errors.Join(failures...)
}
