package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

// openAPIDocuments checks what the document shows, and the names that it gives.
func openAPIDocuments() []Check {
	return []Check{
		{Says: "describes itself in OpenAPI 3.1, with the name and the version of the service",
			Rules: []string{"H11"}, Step: 12, Run: onSQLiteProject(withDocument(
				program.Settings{"SERVICE_NAME": nameOfService, "SERVICE_VERSION": "1.4.0"}, describesTheService))},
		{Says: "answers as for an unknown address at /openapi.json, unless OPENAPI is public",
			Rules: []string{"H11", "H25"}, Step: 12, Run: hidesOpenAPI},
		{Says: "refuses to start when OPENAPI is neither off nor public",
			Rules: []string{"H11", "P2"}, Step: 12, Run: refusesEachWith(misplacedValue, "OPENAPI")},
		{Says: "shows neither its health, nor OpenAPI itself, nor a received webhook in OpenAPI",
			Rules: []string{"H11"}, Step: 12, Run: onOrderWitness(onSQLiteProject(
				withDocument(webhookSecrets(), leavesOutOtherAddresses)))},
		{Says: "names each operation after its domain and its action in OpenAPI, and gives a name once",
			Rules: []string{"H11"}, Step: 12, Run: onDocumentedAccountServer(namesOperations)},
		{Says: "names each schema after its domain and its class in OpenAPI, and those of the core alone",
			Rules: []string{"H11"}, Step: 12, Run: onDocumentedAccountServer(namesSchemas)},
		{Says: "files each operation under the first word of its address in OpenAPI",
			Rules: []string{"H11"}, Step: 12, Run: onDocumentedAccountServer(tagsOperations)},
	}
}

func describesTheService(_ context.Context, server documentedServer) error {
	return errors.Join(
		isWritten("the title", server.document.In("info", "title"), quoted(nameOfService)),
		isWritten("the version", server.document.In("info", "version"), `"1.4.0"`),
	)
}

func hidesOpenAPI(ctx context.Context, witness Witness) error {
	return checkEach(map[string]program.Settings{
		"OPENAPI=off": {"OPENAPI": "off"}, "without OPENAPI": nil,
	}, func(settings program.Settings) error {
		return onNewSQLiteServer(settings, func(ctx context.Context, server *program.Server) error {
			return api.Client{Address: server.Address}.Get(ctx, openAPIDocument).
				RefusesWith(http.StatusNotFound, "route_not_found")
		})(ctx, witness)
	})
}

func leavesOutOtherAddresses(_ context.Context, server documentedServer) error {
	shown := server.document.In("paths").Names()

	var failures []error

	for _, path := range []string{orders, orders + "/{orderId}", subscribers} {
		if !slices.Contains(shown, path) {
			failures = append(failures, fmt.Errorf("OpenAPI does not show %s", path))
		}
	}

	for _, path := range shown {
		if strings.HasPrefix(path, "/health") || path == openAPIDocument || strings.HasPrefix(path, "/v1/webhooks/") {
			failures = append(failures, fmt.Errorf("OpenAPI shows %s", path))
		}
	}

	return errors.Join(failures...)
}

func namesOperations(_ context.Context, server documentedServer) error {
	const nothing = "null"

	expected := map[string]string{
		"POST " + users:              `"usersCreateUser"`,
		"POST " + notes:              `"notesWriteNote"`,
		"GET " + sessions:            `"listSessions"`,
		"POST " + publicGreetings:    `"notesGreet"`,
		"POST " + teamGreetings:      `"usersGreet"`,
		"POST " + teamAdminGreetings: nothing,
		"POST " + adminTeamGreetings: nothing,
	}

	failures := []error{server.namesOperationsOnce()}

	for operation, name := range expected {
		written := server.operation(operation)
		if !written.IsThere() {
			failures = append(failures, fmt.Errorf("OpenAPI does not show %s", operation))

			continue
		}

		failures = append(failures, isWritten("the operationId of "+operation, written.In("operationId"), name))
	}

	return errors.Join(failures...)
}

func (s documentedServer) namesOperationsOnce() error {
	seen := map[string]string{}

	for _, operation := range s.operations() {
		name := s.operation(operation).In("operationId").Text()
		if first, isTaken := seen[name]; isTaken && name != "" {
			return fmt.Errorf("in OpenAPI, %s and %s have the name %s", first, operation, name)
		}

		seen[name] = operation
	}

	return nil
}

func namesSchemas(_ context.Context, server documentedServer) error {
	created := jsonBody(server.document.Operation(http.MethodPost, notes).In("responses", "201"))
	sent := jsonBody(server.document.Operation(http.MethodPost, users).In("requestBody"))

	failures := []error{
		isReference(created, "NotesNoteView"), isReference(sent, "UsersCreateUserInput"),
	}

	for _, name := range []string{"SessionView", "Problem"} {
		if !server.document.In("components", "schemas", name).IsThere() {
			failures = append(failures, fmt.Errorf("OpenAPI has no schema %s", name))
		}
	}

	return errors.Join(failures...)
}

func tagsOperations(_ context.Context, server documentedServer) error {
	var failures []error

	for path, tag := range map[string]string{
		notes: "notes", notes + "/{noteId}/copies": "notes", teamGreetings: "team-greetings",
		sessions + "/current": "sessions",
	} {
		methods := server.document.Methods(path)
		if len(methods) == 0 {
			failures = append(failures, fmt.Errorf("OpenAPI does not show %s", path))
		}

		for _, method := range methods {
			tags := server.document.Operation(method, path).In("tags")
			failures = append(failures, isWritten("the tags of "+path, tags, "["+quoted(tag)+"]"))
		}
	}

	return errors.Join(failures...)
}
