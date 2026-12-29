// Command conformance checks that a core of Orbel keeps the rules that the five languages share.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"syscall"

	"github.com/orbelhq/conformance/checks"
	"github.com/orbelhq/conformance/program"
)

const lastStep = 15

// selection says which checks to do.
type selection struct {
	step         int
	rule         string
	hasContainer bool
}

func main() {
	step := flag.Int("step", lastStep, "do the checks up to this step of the construction")
	database := flag.String("database", "", "the address of an empty MySQL or PostgreSQL database, instead of SQLite")
	rule := flag.String("rule", "", "do only the checks of this rule, such as H6")
	noContainer := flag.Bool(
		"no-container",
		false,
		"the core builds its classes in plain code, as in Go, Rust and Node.js",
	)

	flag.Usage = func() {
		_, err := fmt.Fprintln(
			flag.CommandLine.Output(),
			"Usage: conformance [-step 3] [-rule H6] [-database postgresql://…] [-no-container] <directory of the witness>",
		)
		if err == nil {
			flag.PrintDefaults()
		}
	}

	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	chosen := selection{*step, *rule, !*noContainer}.apply(checks.All())

	witness, err := program.New(flag.Arg(0), *database)
	if err == nil {
		err = runChecks(ctx, witness, chosen)
	}

	stop()

	if err != nil {
		fmt.Fprintln(os.Stderr, "conformance:", err)
		os.Exit(1)
	}
}

func runChecks(ctx context.Context, witness program.Program, chosen []checks.Check) error {
	path, err := filepath.Abs(witness.Directory)
	if err != nil {
		return err
	}

	witness.Directory = path

	results, err := run(ctx, witness, chosen)
	if err != nil {
		return err
	}

	return report(os.Stdout, results)
}

func (c selection) apply(all []checks.Check) []checks.Check {
	return slices.DeleteFunc(all, func(check checks.Check) bool {
		return check.Step > c.step || (check.OfContainer && !c.hasContainer) ||
			(c.rule != "" && !slices.Contains(check.Rules, c.rule))
	})
}
