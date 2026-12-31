// Command conformance checks that a core of Orbel keeps the rules that the five languages share.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"syscall"
	"time"

	"github.com/orbelhq/conformance/checks"
	"github.com/orbelhq/conformance/program"
)

const (
	lastStep = 15
	// checksAtOnce is how many checks work with the core together.
	checksAtOnce = 8
)

// selection says which checks to do.
type selection struct {
	step         int
	rule         string
	hasContainer bool
	// isShort leaves out the checks whose limit is over `longestShortCheck`.
	isShort bool
}

// longestShortCheck is how long one check of a short run may last.
const longestShortCheck = 10 * time.Minute

func isLong(check checks.Check) bool { return check.Limit > longestShortCheck }

func main() {
	step := flag.Int("step", lastStep, "do the checks up to this step of the construction")
	database := flag.String("database", "", "the address of an empty MySQL or PostgreSQL database, instead of SQLite")
	rule := flag.String("rule", "", "do only the checks of this rule, such as H6")
	noContainer := flag.Bool(
		"no-container",
		false,
		"the core builds its classes in plain code, as in Go, Rust and Node.js",
	)

	short := flag.Bool("short", false, "leave out the checks that take more than 10 minutes, and name them")

	flag.Usage = func() {
		_, err := fmt.Fprintln(
			flag.CommandLine.Output(),
			"Usage: conformance [options] <directory of the witness>",
		)
		if err == nil {
			flag.PrintDefaults()
		}
	}

	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	chosen := selection{*step, *rule, !*noContainer, *short}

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

func runChecks(ctx context.Context, witness program.Program, chosen selection) error {
	path, err := filepath.Abs(witness.Directory)
	if err != nil {
		return err
	}

	witness.Directory = path

	results, err := run(ctx, witness, chosen.apply(checks.All()), checksAtOnce)
	if err != nil {
		return err
	}

	return errors.Join(nameLeftOut(os.Stdout, chosen.leftOut(checks.All())), report(os.Stdout, results))
}

func (c selection) apply(all []checks.Check) []checks.Check {
	return slices.DeleteFunc(all, func(check checks.Check) bool { return !c.asksFor(check) || c.isShort && isLong(check) })
}

// leftOut gives the checks that only a short run does not do.
func (c selection) leftOut(all []checks.Check) []checks.Check {
	return slices.DeleteFunc(all, func(check checks.Check) bool {
		return !c.asksFor(check) || !c.isShort || !isLong(check)
	})
}

func (c selection) asksFor(check checks.Check) bool {
	return check.Step <= c.step && (c.hasContainer || !check.OfContainer) &&
		(c.rule == "" || slices.Contains(check.Rules, c.rule))
}
