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
	"runtime"
	"slices"
	"syscall"
	"time"

	"github.com/orbelhq/conformance/checks"
	"github.com/orbelhq/conformance/program"
)

const (
	lastStep = 15
	// mostChecksAtOnce is how many checks work with the core together, on a machine that has enough processors.
	mostChecksAtOnce = 8
	// checksPerProcessor is more than one, because a check often waits. With four for each of two processors, some
	// checks reached their limit while a server started.
	checksPerProcessor = 2
)

// selection says which checks to do.
type selection struct {
	fromStep     int
	step         int
	rule         string
	hasContainer bool
	// isShort leaves out the checks whose limit is over `longestShortCheck`.
	isShort bool
	// isWithoutAuth leaves out the checks that need the package `auth`.
	isWithoutAuth bool
	// isWithoutMemory leaves out the checks that compare the memory of a server with a limit.
	isWithoutMemory bool
	// isWithoutInterruption leaves out the checks that need a core that can interrupt a write.
	isWithoutInterruption bool
	shard                 shard
}

// longestShortCheck is how long one check of a short run may last.
const longestShortCheck = 10 * time.Minute

func isLong(check checks.Check) bool { return check.Limit > longestShortCheck }

func main() {
	chosen, database := readOptions()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)

	witness, err := program.New(flag.Arg(0), database)
	if err == nil {
		err = runChecks(ctx, witness, chosen)
	}

	stop()

	if err != nil {
		fmt.Fprintln(os.Stderr, "conformance:", err)
		os.Exit(1)
	}
}

func readOptions() (chosen selection, database string) {
	flag.IntVar(&chosen.fromStep, "from-step", 1, "do the checks from this step of the construction")
	flag.IntVar(&chosen.step, "step", lastStep, "do the checks up to this step of the construction")
	flag.StringVar(&database, "database", "", "the address of an empty MySQL or PostgreSQL database, instead of SQLite")
	flag.StringVar(&chosen.rule, "rule", "", "do only the checks of this rule, such as H6")
	noContainer := flag.Bool(
		"no-container",
		false,
		"the core builds its classes in plain code, as in Go, Rust and Node.js",
	)
	chosen.addLeaveOutOptions()
	flag.Var(&chosen.shard, "shard", "do one part of the checks, such as `1/2` on one machine and 2/2 on another")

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

	chosen.hasContainer = !*noContainer

	return chosen, database
}

// addLeaveOutOptions adds the options that leave checks out: a run names each one that it does not do.
func (c *selection) addLeaveOutOptions() {
	flag.BoolVar(&c.isShort, "short", false, "leave out the checks that take more than 10 minutes, and name them")
	flag.BoolVar(
		&c.isWithoutAuth,
		"no-auth",
		false,
		"for a core alone: leave out the checks that need the package auth, and name them",
	)
	flag.BoolVar(
		&c.isWithoutMemory,
		"no-memory",
		false,
		"for a run that measures the coverage: leave out the checks that limit the memory of a server, and name them",
	)
	flag.BoolVar(
		&c.isWithoutInterruption,
		"no-write-interruption",
		false,
		"for PHP, which cannot interrupt a write: leave out the checks that need it, and name them",
	)
}

func runChecks(ctx context.Context, witness program.Program, chosen selection) error {
	path, err := filepath.Abs(witness.Directory)
	if err != nil {
		return err
	}

	witness.Directory = path

	atOnce := min(mostChecksAtOnce, checksPerProcessor*runtime.GOMAXPROCS(0))

	results, err := run(ctx, witness, chosen.apply(checks.All()), atOnce)
	if err != nil {
		return err
	}

	return errors.Join(nameLeftOut(os.Stdout, chosen.leftOut(checks.All())), report(os.Stdout, results))
}

func (c selection) apply(all []checks.Check) []checks.Check {
	return c.shard.pick(slices.DeleteFunc(all, func(check checks.Check) bool {
		return !c.asksFor(check) || c.skips(check)
	}))
}

// leftOut gives the checks that the other options ask for, and that this run skips.
func (c selection) leftOut(all []checks.Check) []checks.Check {
	return slices.DeleteFunc(all, func(check checks.Check) bool {
		return !c.asksFor(check) || !c.skips(check)
	})
}

func (c selection) skips(check checks.Check) bool {
	return c.isShort && isLong(check) || c.isWithoutAuth && check.OfAuthPackage ||
		c.isWithoutMemory && check.MeasuresMemory ||
		c.isWithoutInterruption && check.InterruptsWrite
}

func (c selection) asksFor(check checks.Check) bool {
	return c.fromStep <= check.Step && check.Step <= c.step && (c.hasContainer || !check.OfContainer) &&
		(c.rule == "" || slices.Contains(check.Rules, c.rule))
}
