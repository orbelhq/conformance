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

func main() {
	step := flag.Int("step", lastStep, "do the checks up to this step of the construction")
	rule := flag.String("rule", "", "do only the checks of this rule, such as H6")

	flag.Usage = func() {
		if _, err := fmt.Fprintln(flag.CommandLine.Output(), "Usage: conformance [-step 3] [-rule H6] <directory of the witness>"); err == nil {
			flag.PrintDefaults()
		}
	}

	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := conform(ctx, flag.Arg(0), choose(checks.All(), *step, *rule))

	stop()

	if err != nil {
		fmt.Fprintln(os.Stderr, "conformance:", err)
		os.Exit(1)
	}
}

func conform(ctx context.Context, directory string, chosen []checks.Check) error {
	path, err := filepath.Abs(directory)
	if err != nil {
		return err
	}

	results, err := run(ctx, program.Program{Directory: path}, chosen)
	if err != nil {
		return err
	}

	return report(os.Stdout, results)
}

func choose(all []checks.Check, step int, rule string) []checks.Check {
	return slices.DeleteFunc(all, func(check checks.Check) bool {
		return check.Step > step || (rule != "" && !slices.Contains(check.Rules, rule))
	})
}
