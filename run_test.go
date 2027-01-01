package main

import (
	"cmp"
	"errors"
	"io/fs"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelhq/conformance/checks"
	"github.com/orbelhq/conformance/databases"
)

func TestNoCheckAcceptsAServerThatKeepsNoRule(t *testing.T) {
	t.Parallel()

	all, witness := checks.All(), emptyWitness(t)

	// The checks that last the longest come first: none of them is then alone at the end.
	slices.SortStableFunc(all, func(one, other checks.Check) int { return cmp.Compare(other.Limit, one.Limit) })

	for name, group := range map[string]struct {
		leftOut func(checks.Check) bool
		atOnce  int
	}{
		// This server does no work, so most checks only wait for what never comes.
		"waiting": {startsSQLDatabase, 32},
		// The start of a database takes the processors and the memory.
		"on databases": {func(check checks.Check) bool { return !startsSQLDatabase(check) }, 10},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			results, err := run(t.Context(), witness, slices.DeleteFunc(slices.Clone(all), group.leftOut), group.atOnce)
			if err != nil {
				t.Fatal(err)
			}

			areAllRefusals(t, results)
		})
	}
}

// startsSQLDatabase reads the name of a check, which says its database. A few others start one too.
func startsSQLDatabase(check checks.Check) bool {
	return strings.Contains(check.Says, "MySQL") || strings.Contains(check.Says, "PostgreSQL")
}

func areAllRefusals(t *testing.T, results []result) {
	t.Helper()

	for _, one := range results {
		if one.err == nil {
			t.Errorf("this check accepts anything: the core %s", one.check.Says)
		}

		// Such an error comes before the rule of the check is tried, and would hide a check that accepts anything.
		if errors.Is(one.err, databases.ErrDocker) || errors.Is(one.err, fs.ErrNotExist) {
			t.Errorf("Docker or a missing file stopped this check: the core %s: %v", one.check.Says, one.err)
		}
	}
}

func TestReportsWhatFailedAndWhy(t *testing.T) {
	t.Parallel()

	var out strings.Builder

	err := report(&out, []result{
		{check: checks.Check{Says: "stays up", Rules: []string{"H6"}}},
		{check: checks.Check{Says: "keeps a day", Rules: []string{"H6", "E8"}}, err: errors.New("the day is lost")},
	})
	if err == nil || err.Error() != "1 of 2 checks failed" {
		t.Errorf("the error is %v", err)
	}

	for _, expected := range []string{"ok      H6", "FAILED  H6 E8", "The core keeps a day.\n        the day is lost\n"} {
		if !strings.Contains(out.String(), expected) {
			t.Errorf("%q is not in the report:\n%s", expected, out.String())
		}
	}
}

func TestNeverSaysOKWithoutACheck(t *testing.T) {
	t.Parallel()

	if report(&strings.Builder{}, nil) == nil {
		t.Error("nothing was checked, and the report says OK")
	}
}

func TestChoosesByStepRuleAndContainer(t *testing.T) {
	t.Parallel()

	all := func() []checks.Check {
		return []checks.Check{
			{Step: 3, Rules: []string{"H6"}},
			{Step: 3, Rules: []string{"H8"}},
			{Step: 4, Rules: []string{"H6"}},
			{Step: 5, Rules: []string{"I2"}, OfContainer: true},
		}
	}

	for _, asked := range []struct {
		choice   selection
		expected int
	}{
		{selection{step: 2, hasContainer: true}, 0},
		{selection{step: 3, hasContainer: true}, 2},
		{selection{step: 4, hasContainer: true}, 3},
		{selection{step: 4, rule: "H6", hasContainer: true}, 2},
		{selection{step: 3, rule: "H6", hasContainer: true}, 1},
		{selection{step: 5, hasContainer: true}, 4},
		{selection{step: 5}, 3},
		{selection{fromStep: 4, step: 5, hasContainer: true}, 2},
		{selection{fromStep: 4, step: 4, hasContainer: true}, 1},
		{selection{fromStep: 4, step: 3, hasContainer: true}, 0},
	} {
		if found := len(asked.choice.apply(all())); found != asked.expected {
			t.Errorf("%+v gives %d checks, expected %d", asked.choice, found, asked.expected)
		}
	}
}

func TestNamesWhatARunLeavesOut(t *testing.T) {
	t.Parallel()

	all := func() []checks.Check {
		return []checks.Check{
			{Says: "answers", Step: 3, Rules: []string{"H6"}, Limit: 10 * time.Minute},
			{Says: "keeps its memory", Step: 9, Rules: []string{"M10"}, Limit: 11 * time.Minute},
			{Says: "sends a code", Step: 11, Rules: []string{"J24"}, OfAuthPackage: true},
		}
	}

	for _, asked := range []struct {
		choice   selection
		done     int
		expected string
	}{
		{selection{step: 9, isShort: true}, 1, "NOT RUN M10            The core keeps its memory.\n"},
		{selection{step: 9}, 2, ""},
		{selection{step: 3, isShort: true}, 1, ""},
		{selection{step: 9, rule: "M10"}, 1, ""},
		{selection{step: 11}, 3, ""},
		{selection{step: 11, isWithoutAuth: true}, 2, "NOT RUN J24            The core sends a code.\n"},
	} {
		var out strings.Builder

		if err := nameLeftOut(&out, asked.choice.leftOut(all())); err != nil {
			t.Fatal(err)
		}

		if done := len(asked.choice.apply(all())); done != asked.done || out.String() != asked.expected {
			t.Errorf("%+v does %d checks and says %q", asked.choice, done, out.String())
		}
	}
}
