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

// refusal is a start that must fail.
type refusal struct {
	settings program.Settings
	says     []string
}

// check that the program ends with an error, and that what it wrote holds each word.
func (r refusal) check(ctx context.Context, bench Bench) error {
	_, err := r.output(ctx, bench)

	return err
}

// output gives what the program wrote, even when the refusal is not the expected one.
func (r refusal) output(ctx context.Context, bench Bench) (string, error) {
	server, err := bench.Program.Launch(ctx, r.settings)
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
