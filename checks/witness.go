package checks

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"

	"github.com/orbelhq/conformance/api"
)

// The addresses of the witness. WITNESS.md describes them.
const (
	visits          = "/v1/visits"
	countries       = "/v1/countries/"
	failures        = "/v1/failures"
	unwritable      = "/v1/unwritable-answers"
	pauses          = "/v1/pauses/"
	longPauses      = "/v1/long-pauses/"
	noteCounts      = "/v1/note-counts"
	remarks         = "/v1/remarks"
	libraryMessages = "/v1/library-messages"
	privateRemarks  = "/v1/private-remarks"
	parcels         = "/v1/parcels"
	unknownPlace    = "/v1/nothing-here"
)

// visitBody is a right visit, with more fields when they are given, such as `"guests":2`.
func visitBody(more ...string) string {
	fields := append([]string{`"startsAt":"2027-01-05T10:00:00Z"`, `"phones":["+33612345678"]`}, more...)

	return objectOf(fields...)
}

// objectOf writes a JSON object with these fields.
func objectOf(fields ...string) string {
	return "{" + strings.Join(fields, ",") + "}"
}

// field writes one field of a JSON object.
func field(name, value string) string {
	return quoted(name) + ":" + quoted(value)
}

func quoted(text string) string {
	written, err := json.Marshal(text)
	if err != nil {
		return `""`
	}

	return string(written)
}

// textOf reads one field of the JSON object of an answer, which must be a text that is not empty.
func textOf(answer api.Answer, status int, name string) (string, error) {
	var fields map[string]any

	if err := answer.Read(status, &fields); err != nil {
		return "", err
	}

	text, isText := fields[name].(string)
	if !isText || text == "" {
		return "", answer.Wrong("the answer has no text in %q", name)
	}

	return text, nil
}

// eachOn runs each of these checks on the witness that `on` gives.
func eachOn(on func(func(context.Context, Witness) error) func(context.Context, Witness) error, all []Check) []Check {
	for number, one := range all {
		all[number].Run = on(one.Run)
	}

	return all
}

// onWitnessIn gives a check another witness, which has its own folder in the first one and its own tables, so a
// database of its own.
func onWitnessIn(folder string, run func(context.Context, Witness) error) func(context.Context, Witness) error {
	return func(ctx context.Context, witness Witness) error {
		witness.Program.Directory = filepath.Join(witness.Program.Directory, folder)
		witness.Program.Database = ""

		return run(ctx, witness)
	}
}
