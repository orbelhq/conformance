package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/orbelhq/conformance/checks"
	"github.com/orbelhq/conformance/program"
)

const (
	checksAtOnce = 8
	checkLimit   = 2 * time.Minute
)

type result struct {
	check checks.Check
	err   error
}

// run does the checks against one shared server, several at once, and gives the results in the order of the checks.
func run(ctx context.Context, witness program.Program, chosen []checks.Check) ([]result, error) {
	server, err := witness.Serve(ctx, nil)
	if err != nil {
		return nil, err
	}

	shared := checks.Witness{Program: witness, Server: server}
	results := make([]result, len(chosen))
	places := make(chan struct{}, checksAtOnce)

	var all sync.WaitGroup

	for number, check := range chosen {
		all.Go(func() {
			places <- struct{}{}
			defer func() { <-places }()

			limited, cancel := context.WithTimeout(ctx, max(check.Limit, checkLimit))
			defer cancel()

			results[number] = result{check: check, err: check.Run(limited, shared)}
		})
	}

	all.Wait()

	return results, server.Kill()
}

// report writes one line for each check, then what failed.
func report(out io.Writer, results []result) error {
	failed := 0

	for _, one := range results {
		mark := "ok"
		if one.err != nil {
			mark = "FAILED"
			failed++
		}

		if err := writeLine(out, mark, one.check); err != nil {
			return err
		}

		if err := explain(out, one.err); err != nil {
			return err
		}
	}

	if failed > 0 {
		return fmt.Errorf("%d of %d checks failed", failed, len(results))
	}

	if len(results) == 0 {
		return errors.New("no check was chosen")
	}

	_, err := fmt.Fprintf(out, "\nconformance: OK, %d checks\n", len(results))

	return err
}

// nameLeftOut says which checks a short run does not do: nobody must believe that they passed.
func nameLeftOut(out io.Writer, leftOut []checks.Check) error {
	for _, check := range leftOut {
		if err := writeLine(out, "NOT RUN", check); err != nil {
			return err
		}
	}

	return nil
}

func writeLine(out io.Writer, mark string, check checks.Check) error {
	_, err := fmt.Fprintf(out, "%-7s %-14s The core %s.\n", mark, strings.Join(check.Rules, " "), check.Says)

	return err
}

func explain(out io.Writer, failure error) error {
	if failure == nil {
		return nil
	}

	_, err := fmt.Fprintf(out, "        %s\n", strings.ReplaceAll(failure.Error(), "\n", "\n        "))

	return err
}
