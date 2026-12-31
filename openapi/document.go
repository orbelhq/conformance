// Package openapi reads the document that describes an API, and compares values with its schemas.
package openapi

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

const (
	specificationName = "openapi-3.1.schema.json"
	documentName      = "openapi.json"
)

// specification is the file of the OpenAPI Initiative: https://spec.openapis.org/oas/3.1/schema/2025-09-15.
//
//go:embed openapi-3.1.schema.json
var specification []byte

// Read refuses a document that does not follow OpenAPI 3.1, and gives its root.
func Read(written string) (Part, error) {
	content, err := jsonschema.UnmarshalJSON(strings.NewReader(written))
	if err != nil {
		return Part{}, err
	}

	rules, err := jsonschema.UnmarshalJSON(bytes.NewReader(specification))
	if err != nil {
		return Part{}, err
	}

	compiler := jsonschema.NewCompiler()
	if err = errors.Join(
		compiler.AddResource(specificationName, rules), compiler.AddResource(documentName, content),
	); err != nil {
		return Part{}, err
	}

	schema, err := compiler.Compile(specificationName)
	if err != nil {
		return Part{}, err
	}

	if err = schema.Validate(content); err != nil {
		return Part{}, fmt.Errorf("the document does not follow OpenAPI 3.1: %w", err)
	}

	return Part{root: content, value: content, compiler: compiler}, nil
}

// Part is a place in the document.
type Part struct {
	root, value any
	pointer     string
	compiler    *jsonschema.Compiler
}

// In goes down by these names. It follows the `$ref` of a part for the names that this part does not write itself.
// The part that nobody wrote is absent.
func (p Part) In(names ...string) Part {
	for _, name := range names {
		p = p.child(name)
	}

	return p
}

func (p Part) child(name string) Part {
	for _, one := range p.withReferences() {
		if value, isWritten := one.fields()[name]; isWritten {
			one.value = value
			one.pointer += "/" + strings.NewReplacer("~", "~0", "/", "~1").Replace(name)

			return one
		}
	}

	return Part{}
}

// withReferences gives this part, then the one that its `$ref` names, and so on.
func (p Part) withReferences() []Part {
	const longestChain = 10

	parts := []Part{p}

	for p.Reference() != "" && len(parts) < longestChain {
		p = p.target()
		parts = append(parts, p)
	}

	return parts
}

// target is what `$ref` names, such as #/components/schemas/Problem. The document refers only to itself.
func (p Part) target() Part {
	target := Part{root: p.root, value: p.root, compiler: p.compiler}

	for name := range strings.SplitSeq(strings.TrimPrefix(p.Reference(), "#/"), "/") {
		target = target.child(strings.NewReplacer("~1", "/", "~0", "~").Replace(name))
	}

	return target
}

// Reference is the text of `$ref` in this part, or nothing.
func (p Part) Reference() string {
	return Part{value: p.fields()["$ref"]}.Text()
}

// fields are those of an object. Another value has none.
func (p Part) fields() map[string]any {
	if fields, isObject := p.value.(map[string]any); isObject {
		return fields
	}

	return nil
}

// IsThere says whether the document has this part.
func (p Part) IsThere() bool {
	return p.value != nil
}

// Text is empty when this part is no text.
func (p Part) Text() string {
	if text, isText := p.value.(string); isText {
		return text
	}

	return ""
}

// JSON is the part as the document writes it.
func (p Part) JSON() string {
	written, err := json.Marshal(p.value)
	if err != nil {
		return err.Error()
	}

	return string(written)
}
