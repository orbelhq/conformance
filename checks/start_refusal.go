package checks

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/orbelhq/conformance/program"
)

const refusalLimit = 15 * time.Second

// startRefusal is a start that must fail.
type startRefusal struct {
	settings program.Settings
	says     []string
}

// check that the program ends with an error, and that what it wrote holds each word.
func (r startRefusal) check(ctx context.Context, witness Witness) error {
	_, err := r.output(ctx, witness)

	return err
}

// output gives what the program wrote, even when the refusal is not the expected one.
func (r startRefusal) output(ctx context.Context, witness Witness) (string, error) {
	server, err := witness.Program.Launch(ctx, r.settings)
	if err != nil {
		return "", err
	}

	code, err := server.WaitForExit(ctx, refusalLimit)
	output := server.Output.Text()

	err = errors.Join(err, server.Kill())
	if err != nil {
		return output, err
	}

	if code == 0 {
		return output, errors.New("the program ended with the code 0, as if all was well")
	}

	for _, word := range r.says {
		if !strings.Contains(output, word) {
			return output, fmt.Errorf("the refusal does not say %q: %s", word, server.Output.Excerpt())
		}
	}

	return output, nil
}
