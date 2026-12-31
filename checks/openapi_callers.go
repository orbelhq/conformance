package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/orbelhq/conformance/openapi"
)

// openAPICallers checks what the document says to the one who calls.
func openAPICallers() []Check {
	return []Check{
		{Says: "says in OpenAPI who can call each address, and names neither the guards nor the callers of the project",
			Rules: []string{"H11"}, Step: 12, Run: onAPIKeyWitness(onSQLiteProject(
				withDocument(apiKeySettings(), describesCallers)))},
		{Says: "says in OpenAPI which addresses take an Idempotency-Key, and how long it is",
			Rules: []string{"H10", "H11"}, Step: 12, Run: onSQLiteProject(
				withDocument(keysInDatabase(), describesIdempotencyKeys))},
		{Says: "says in OpenAPI that a sign in takes no Idempotency-Key",
			Rules: []string{"H10"}, Step: 12, Run: onDocumentedAccountServer(takesNoKeyToSignIn)},
	}
}

func describesCallers(_ context.Context, server documentedServer) error {
	var failures []error

	for operation, callers := range map[string][]string{
		"POST " + users: {}, "GET " + privateProfile: {"session"}, "GET " + profile: {"apiKey", "session"},
		"GET " + badgeProfile: {"session"}, "POST " + adminGreetings: {"apiKey", "session"},
		"POST " + transfers: {"session", "signature"}, "POST " + keys: {"session"},
	} {
		if written := server.callersOf(operation); !slices.Equal(written, callers) {
			failures = append(failures, fmt.Errorf("in OpenAPI, %s accepts %q, expected %q", operation, written, callers))
		}
	}

	for _, name := range []string{"session", "apiKey", "signature"} {
		if server.document.In("components", "securitySchemes", name, "description").Text() == "" {
			failures = append(failures, fmt.Errorf("OpenAPI does not say how to call with %s", name))
		}
	}

	for _, name := range []string{"AdminOnly", "BadgeCallers"} {
		if strings.Contains(server.document.JSON(), name) {
			failures = append(failures, fmt.Errorf("OpenAPI names %s, a class of the project", name))
		}
	}

	return errors.Join(failures...)
}

// callersOf lists the ways to call an operation. What it does not say, the document says for all.
func (s documentedServer) callersOf(shown string) []string {
	operation := s.operation(shown)
	if !operation.IsThere() {
		return []string{"not described"}
	}

	security := operation.In("security")
	if !security.IsThere() {
		security = s.document.In("security")
	}

	callers := []string{}
	for _, one := range security.Items() {
		// All the names of one item are needed together.
		callers = append(callers, strings.Join(one.Names(), " and "))
	}

	slices.Sort(callers)

	return callers
}

func describesIdempotencyKeys(_ context.Context, server documentedServer) error {
	failures := []error{}

	for _, path := range []string{parcels, visits, parcelRoute + "/closings"} {
		key := idempotencyKeyOf(server, path)
		values := describedValues{
			accepted: []string{quoted(strings.Repeat("a", 32)), quoted(strings.Repeat("a", 255))},
			refused:  []string{quoted(strings.Repeat("a", 31)), quoted(strings.Repeat("a", 256))},
		}
		failures = append(failures, values.agreeWith("the Idempotency-Key of "+path, key.In("schema")))

		if key.In("description").Text() == "" || key.In("required").JSON() == "true" {
			failures = append(failures, fmt.Errorf("Idempotency-Key is not optional, with a sentence: %s", key.JSON()))
		}
	}

	return errors.Join(append(failures, takesNoKey(server, parcels+"/search"), takesNoKey(server, sentPauses))...)
}

func takesNoKeyToSignIn(_ context.Context, server documentedServer) error {
	if !idempotencyKeyOf(server, notes).IsThere() {
		return fmt.Errorf("in OpenAPI, POST %s has no Idempotency-Key", notes)
	}

	return takesNoKey(server, sessions)
}

func takesNoKey(server documentedServer, path string) error {
	if !server.document.Operation(http.MethodPost, path).IsThere() {
		return fmt.Errorf("OpenAPI does not show POST %s", path)
	}

	if idempotencyKeyOf(server, path).IsThere() {
		return fmt.Errorf("in OpenAPI, POST %s takes an Idempotency-Key", path)
	}

	return nil
}

func idempotencyKeyOf(server documentedServer, path string) openapi.Part {
	return server.document.Operation(http.MethodPost, path).Parameter("header", "Idempotency-Key")
}
