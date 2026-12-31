package openapi_test

import (
	"strings"
	"testing"

	"github.com/orbelhq/conformance/openapi"
)

const written = `{
	"openapi": "3.1.0",
	"info": {"title": "Dinners", "version": "1.0.0"},
	"paths": {
		"/v1/guests": {"get": {"responses": {"200": {"description": "How many", "content": {
			"application/json": {"schema": {"type": "integer", "minimum": 1}}
		}}}}},
		"/v1/visits/{visitId}": {
			"summary": "One visit",
			"parameters": [
				{"name": "visitId", "in": "path", "required": true, "schema": {"type": "string"}}
			],
			"get": {
				"parameters": [
					{"$ref": "#/components/parameters/limit"}
				],
				"responses": {"200": {"description": "The visit", "content": {
					"application/json": {"schema": {"$ref": "#/components/schemas/VisitView", "default": {}}}
				}}}
			}
		}
	},
	"components": {
		"parameters": {"limit": {"name": "limit", "in": "query", "schema": {"type": "integer", "maximum": 100}}},
		"schemas": {
			"VisitView": {"type": "object", "properties": {
				"guests": {"$ref": "#/paths/~1v1~1guests/get/responses/200/content/application~1json/schema"}
			}},
			"Loop": {"$ref": "#/components/schemas/Loop"}
		}
	}
}`

func read(t *testing.T) openapi.Part {
	t.Helper()

	document, err := openapi.Read(written)
	if err != nil {
		t.Fatal(err)
	}

	return document
}

func TestRefusesADocumentThatDoesNotFollowOpenAPI(t *testing.T) {
	t.Parallel()

	for name, wrong := range map[string]string{
		"no JSON":         "{",
		"another version": strings.Replace(written, "3.1.0", "3.0.3", 1),
		"no title":        strings.Replace(written, `"title": "Dinners", `, "", 1),
	} {
		if _, err := openapi.Read(wrong); err == nil {
			t.Errorf("a document with %s is accepted", name)
		}
	}
}

func TestFollowsTheReferencesOfADocument(t *testing.T) {
	t.Parallel()

	operation := read(t).Operation("GET", "/v1/visits/{visitId}")
	answer := operation.In("responses", "200", "content", "application/json")

	if name := answer.In("schema").Reference(); name != "#/components/schemas/VisitView" {
		t.Errorf("the reference is %q", name)
	}

	if written := answer.In("schema", "default").JSON(); written != "{}" {
		t.Errorf("the default value beside the reference is %s", written)
	}

	if least := answer.In("schema", "properties", "guests", "minimum").JSON(); least != "1" {
		t.Errorf("the fewest guests are %s", least)
	}

	if limit := operation.Parameter("query", "limit").In("schema", "maximum").JSON(); limit != "100" {
		t.Errorf("the largest limit is %s", limit)
	}

	if !operation.Parameter("path", "visitId").IsThere() {
		t.Error("the parameter of the whole path is absent")
	}

	if operation.Parameter("header", "limit").IsThere() || operation.In("responses", "404", "content").IsThere() {
		t.Error("a part that nobody wrote is there")
	}
}

func TestReadsAReferenceToItselfWithoutAnEnd(t *testing.T) {
	t.Parallel()

	if read(t).In("components", "schemas", "Loop", "type").IsThere() {
		t.Error("the loop has a type")
	}
}

func TestListsTheMethodsOfAPath(t *testing.T) {
	t.Parallel()

	if methods := read(t).Methods("/v1/visits/{visitId}"); len(methods) != 1 || methods[0] != "get" {
		t.Errorf("the methods are %q, expected only get", methods)
	}
}

func TestComparesAValueWithASchema(t *testing.T) {
	t.Parallel()

	schema := read(t).In("components", "schemas", "VisitView")

	if err := schema.Refusal(`{"guests":1}`); err != nil {
		t.Error(err)
	}

	for _, wrong := range []string{`{"guests":0}`, `{"guests":"1"}`, "[]", "{"} {
		if schema.Refusal(wrong) == nil {
			t.Errorf("the schema accepts %s", wrong)
		}
	}

	if schema.In("properties", "colour").Refusal("1") == nil {
		t.Error("a schema that nobody wrote accepts a value")
	}
}
