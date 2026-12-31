package checks

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/openapi"
	"github.com/orbelhq/conformance/program"
)

const (
	openAPIDocument = "/openapi.json"
	parcelRoute     = parcels + "/{parcelId}"
)

func openAPIChecks() []Check {
	return slices.Concat(openAPIDocuments(), openAPIInputs(), openAPIAnswers(), openAPICallers())
}

// documentedServer is a running server that shows its document of OpenAPI.
type documentedServer struct {
	projectServer

	document openapi.Part
}

// onDocumentedServer gives a check the first witness, on a new SQLite file.
func onDocumentedServer(run func(context.Context, documentedServer) error) func(context.Context, Witness) error {
	return onSQLiteProject(withDocument(nil, run))
}

// withDocument starts the server of a project with these settings, and reads its document.
func withDocument(
	settings program.Settings, run func(context.Context, documentedServer) error,
) func(context.Context, project) error {
	return func(ctx context.Context, own project) error {
		own.settings["OPENAPI"] = "public"
		maps.Copy(own.settings, settings)

		return own.withServer(ctx, nil, func(ctx context.Context, server projectServer) error {
			document, err := readOpenAPI(ctx, server.client)
			if err != nil {
				return err
			}

			return run(ctx, documentedServer{server, document})
		})
	}
}

func readOpenAPI(ctx context.Context, client api.Client) (openapi.Part, error) {
	answer := client.Get(ctx, openAPIDocument)
	if err := answer.Is(http.StatusOK); err != nil {
		return openapi.Part{}, err
	}

	return openapi.Read(answer.Body)
}

func onDocumentedAccountServer(run func(context.Context, documentedServer) error) func(context.Context, Witness) error {
	settings := keysInDatabase()
	settings["ENCRYPTION_KEY"] = encryptionKey("a")

	return onAccountWitness(onSQLiteProject(withDocument(settings, run)))
}

// operations lists what the document shows, such as POST /v1/visits.
func (s documentedServer) operations() []string {
	var shown []string

	for _, path := range s.document.In("paths").Names() {
		for _, method := range s.document.Methods(path) {
			shown = append(shown, strings.ToUpper(method)+" "+path)
		}
	}

	return shown
}

// operation finds one by its text, such as POST /v1/visits.
func (s documentedServer) operation(shown string) openapi.Operation {
	method, path, _ := strings.Cut(shown, " ")

	return s.document.Operation(method, path)
}

// isWritten compares a part of the document with the JSON that the rules ask for.
func isWritten(place string, part openapi.Part, expected string) error {
	if written := part.JSON(); written != expected {
		return fmt.Errorf("in OpenAPI, %s is %s, expected %s", place, written, expected)
	}

	return nil
}

// isReference wants a schema that has a name, and not its content at this place.
func isReference(schema openapi.Part, name string) error {
	if written := schema.Reference(); written != "#/components/schemas/"+name {
		return fmt.Errorf("in OpenAPI, the schema is %.300s, expected a reference to %s", schema.JSON(), name)
	}

	return nil
}

// jsonBody gives the schema of what an operation receives, or answers, in JSON.
func jsonBody(of openapi.Part) openapi.Part {
	return of.In("content", "application/json", "schema")
}
