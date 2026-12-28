package checks

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"

	"github.com/orbelhq/conformance/program"
)

func assembly() []Check {
	return []Check{
		{Says: "refuses to start when nobody keeps a contract", Rules: []string{"I2", "I4"}, Step: 5, Run: refusesTheFault("missing", "LabelPrinter")},
		{Says: "refuses to start when two classes keep the same contract", Rules: []string{"I2", "I4"}, Step: 5, Run: refusesTheFault("double", "LabelPrinter", "PaperPrinter", "ScreenPrinter")},
		{Says: "refuses to start when two classes need each other", Rules: []string{"I2"}, Step: 5, Run: refusesTheFault("circle")},
		{Says: "writes the whole circle of the classes that need each other", Rules: []string{"I2"}, Step: 5, OfContainer: true, Run: writesTheCircle},
	}
}

func refusesTheFault(name string, says ...string) func(context.Context, Bench) error {
	return func(ctx context.Context, bench Bench) error {
		return refusal{says: says}.check(ctx, faulty(bench, name))
	}
}

// faulty is the bench of a witness that is wrong on purpose.
func faulty(bench Bench, name string) Bench {
	return Bench{Program: program.Program{Directory: filepath.Join(bench.Program.Directory, "faults", name), Database: bench.Program.Database}}
}

func writesTheCircle(ctx context.Context, bench Bench) error {
	output, err := refusal{}.output(ctx, faulty(bench, "circle"))
	if err != nil {
		return err
	}

	// The names can come with their folder, and with any arrow between them.
	circle := regexp.MustCompile(`LeftHand\b.*RightHand\b.*LeftHand\b|RightHand\b.*LeftHand\b.*RightHand\b`)
	if !circle.MatchString(output) {
		return fmt.Errorf("no line writes the circle of LeftHand and RightHand: %.800s", output)
	}

	return nil
}
