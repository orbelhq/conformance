package checks

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"

	"github.com/orbelhq/conformance/program"
)

func dependencyInjection() []Check {
	return []Check{
		{Says: "refuses to start when nobody keeps a contract",
			Rules: []string{"I2", "I4"}, Step: 5,
			Run: refusesFaultyWitness("missing", startRefusal{says: []string{"LabelPrinter"}})},
		{Says: "refuses to start when two classes keep the same contract",
			Rules: []string{"I2", "I4"}, Step: 5,
			Run: refusesFaultyWitness("double", startRefusal{says: []string{"LabelPrinter", "PaperPrinter", "ScreenPrinter"}})},
		{Says: "refuses to start when two classes need each other",
			Rules: []string{"I2"}, Step: 5, Run: refusesFaultyWitness("circle", startRefusal{})},
		{Says: "writes the whole circle of the classes that need each other",
			Rules: []string{"I2"}, Step: 5, OfContainer: true, Run: writesTheWholeCycle},
	}
}

func refusesFaultyWitness(name string, expected startRefusal) func(context.Context, Witness) error {
	return func(ctx context.Context, witness Witness) error {
		return expected.check(ctx, faultyWitness(witness, name))
	}
}

// faultyWitness gives one of the small witnesses that are wrong on purpose.
func faultyWitness(witness Witness, name string) Witness {
	return Witness{
		Program: program.Program{
			Directory: filepath.Join(witness.Program.Directory, "faults", name),
			Database:  witness.Program.Database,
		},
	}
}

func writesTheWholeCycle(ctx context.Context, witness Witness) error {
	output, err := startRefusal{}.output(ctx, faultyWitness(witness, "circle"))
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
