package checks

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/orbelhq/conformance/api"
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

// refusesEachWith gives this value to one setting at a time. The refusal names the setting.
func refusesEachWith(value string, settings ...string) func(context.Context, Witness) error {
	return func(ctx context.Context, witness Witness) error {
		var failures []error

		for _, setting := range settings {
			failures = append(failures, startRefusal{program.Settings{setting: value}, []string{setting}}.check(ctx, witness))
		}

		return errors.Join(failures...)
	}
}

// stopsWithoutAnswering asks a program that must refuse to start, until it ends: no request may get an answer.
func stopsWithoutAnswering(name string) func(context.Context, Witness) error {
	return func(ctx context.Context, witness Witness) error {
		server, err := faultyWitness(witness, name).Program.Launch(ctx, nil)
		if err != nil {
			return err
		}

		return errors.Join(neverAnswers(ctx, server), server.Kill())
	}
}

func neverAnswers(ctx context.Context, server *program.Server) error {
	const pause = 20 * time.Millisecond

	client := api.Client{Address: server.Address}

	for start := time.Now(); time.Since(start) < refusalLimit; {
		if answer := client.Get(ctx, "/health/live"); answer.Failure() == nil {
			return answer.Wrong("the program answered %d before it refused to start", answer.Status)
		}

		if code, err := server.WaitForExit(ctx, pause); err == nil && code != 0 {
			return nil
		}
	}

	return fmt.Errorf("the program still runs after %s", refusalLimit)
}
