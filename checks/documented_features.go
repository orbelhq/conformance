package checks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/orbelhq/conformance/program"
)

func documentedFeatures() []Check {
	return []Check{
		{Says: "shows in OpenAPI an address whose feature is closed, with the name of the feature",
			Rules: []string{"E13"}, Step: 12,
			Run: onNewSQLiteServer(program.Settings{"OPENAPI": "public"}, namesFeaturesInOpenAPI)},
	}
}

func namesFeaturesInOpenAPI(ctx context.Context, server *program.Server) error {
	paths, err := pathsInOpenAPI(ctx, server)
	if err != nil {
		return err
	}

	var failures []error

	for path, expected := range map[string]string{
		previews: `"preview"`, quotes: `"preview"`, countries + "{countryCode}": "absent",
	} {
		if written := featureOf(paths[path]); written != expected {
			failures = append(failures, fmt.Errorf(
				"in OpenAPI, x-feature is %s for GET %s, expected %s", written, path, expected,
			))
		}
	}

	return errors.Join(failures...)
}

// featureOf reads the note of the GET of a path, as JSON.
func featureOf(path json.RawMessage) string {
	var operations struct {
		Get map[string]json.RawMessage `json:"get"`
	}

	if err := json.Unmarshal(path, &operations); err != nil || operations.Get == nil {
		return "not described"
	}

	if note, isWritten := operations.Get["x-feature"]; isWritten {
		return string(note)
	}

	return "absent"
}
