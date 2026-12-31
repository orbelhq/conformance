package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
)

func documentedFeatures() []Check {
	return []Check{
		{Says: "shows in OpenAPI an address whose feature is closed, with the name of the feature",
			Rules: []string{"E13"}, Step: 12, Run: onDocumentedServer(namesFeaturesInOpenAPI)},
	}
}

func namesFeaturesInOpenAPI(_ context.Context, server documentedServer) error {
	const nothing = "null"

	var failures []error

	for path, expected := range map[string]string{
		previews: `"preview"`, quotes: `"preview"`, countryRoute: nothing,
	} {
		operation := server.document.Operation(http.MethodGet, path)
		if !operation.IsThere() {
			failures = append(failures, fmt.Errorf("OpenAPI does not show GET %s", path))
		}

		failures = append(failures, isWritten("x-feature of GET "+path, operation.In("x-feature"), expected))
	}

	return errors.Join(failures...)
}
