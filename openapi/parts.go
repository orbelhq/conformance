package openapi

import (
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// Names are the names of the fields of this part, in the order of the alphabet.
func (p Part) Names() []string {
	names := map[string]any{}
	for _, one := range p.withReferences() {
		maps.Copy(names, one.fields())
	}

	delete(names, "$ref")

	return slices.Sorted(maps.Keys(names))
}

// Items are the parts of this list. Another value has none.
func (p Part) Items() []Part {
	items, isList := p.value.([]any)
	if !isList {
		return nil
	}

	parts := make([]Part, len(items))

	for number, item := range items {
		one := p
		one.value, one.pointer = item, p.pointer+"/"+strconv.Itoa(number)
		parts[number] = one
	}

	return parts
}

// Operation is what a method does at a path, such as GET /v1/orders/{orderId}.
type Operation struct {
	Part

	// shared are the parameters of all the methods of the path.
	shared []Part
}

// Operation finds what a method does at a path.
func (p Part) Operation(method, path string) Operation {
	address := p.In("paths", path)

	return Operation{address.In(strings.ToLower(method)), address.In("parameters").Items()}
}

// Methods are the methods that a path answers, in small letters. A path can also have fields that are no method.
func (p Part) Methods(path string) []string {
	return slices.DeleteFunc(p.In("paths", path).Names(), func(name string) bool {
		return !slices.Contains([]string{"get", "post", "put", "patch", "delete", "head", "options", "trace"}, name)
	})
}

// Parameter gives a parameter by its place, such as query, and its name. The operation wins over its path.
func (o Operation) Parameter(place, name string) Part {
	for _, one := range append(o.In("parameters").Items(), o.shared...) {
		if one.In("in").Text() == place && one.In("name").Text() == name {
			return one
		}
	}

	return Part{}
}

// Refusal says why a JSON text does not follow the schema at this place.
func (p Part) Refusal(written string) error {
	if !p.IsThere() {
		return errors.New("the document has no schema at this place")
	}

	value, err := jsonschema.UnmarshalJSON(strings.NewReader(written))
	if err != nil {
		return err
	}

	schema, err := p.compiler.Compile(documentName + "#" + p.pointer)
	if err != nil {
		return err
	}

	return schema.Validate(value)
}
