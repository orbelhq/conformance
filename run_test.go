package main

import (
	"cmp"
	"errors"
	"hash/crc32"
	"io/fs"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/orbelhq/conformance/checks"
	"github.com/orbelhq/conformance/databases"
)

func TestNoCheckAcceptsAServerThatKeepsNoRule(t *testing.T) {
	t.Parallel()

	// This server does no work, and most checks wait for what never comes: more of them fit in the same time.
	const waitingAtOnce = 32

	// This server has no database: its twin on SQLite already tries the function of a check.
	chosen := slices.DeleteFunc(checks.All(), func(check checks.Check) bool { return check.HasTwinOnSQLite })

	// The checks that last the longest come first: none of them is then alone at the end. The others come in an order
	// without meaning: in the list, those that start a database are neighbours, and too many would start one together.
	slices.SortFunc(chosen, func(one, other checks.Check) int {
		return cmp.Or(cmp.Compare(other.Limit, one.Limit), cmp.Compare(hashOf(one.Says), hashOf(other.Says)))
	})

	pullImages(t)

	results, err := run(t.Context(), emptyWitness(t), chosen, waitingAtOnce)
	if err != nil {
		t.Fatal(err)
	}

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

// pullImages comes before the checks: while Docker unpacks an image, it takes too long to stop a database, and every
// check that waits for the same image starts its database at the same moment.
func pullImages(t *testing.T) {
	t.Helper()

	var all sync.WaitGroup

	for _, database := range checks.Databases() {
		all.Go(func() {
			if err := database.Pull(t.Context()); err != nil {
				t.Error(err)
			}
		})
	}

	all.Wait()

	if t.Failed() {
		t.FailNow()
	}
}

func hashOf(sentence string) uint32 { return crc32.ChecksumIEEE([]byte(sentence)) }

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

// checksWithANeed holds one check for each option that leaves some out, after one that every run does.
func checksWithANeed() []checks.Check {
	return []checks.Check{
		{Says: "answers", Step: 3, Rules: []string{"H6"}, Limit: 10 * time.Minute},
		{Says: "keeps its memory", Step: 9, Rules: []string{"M10"}, Limit: 11 * time.Minute, MeasuresMemory: true},
		{Says: "sends a code", Step: 11, Rules: []string{"J24"}, OfAuthPackage: true},
		{Says: "cuts an answer", Step: 12, Rules: []string{"P11"}, InterruptsWrite: true},
	}
}

func TestNamesWhatARunLeavesOut(t *testing.T) {
	t.Parallel()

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
		{selection{step: 11, isWithoutMemory: true}, 2, "NOT RUN M10            The core keeps its memory.\n"},
		{selection{step: 12, isWithoutInterruption: true}, 3, "NOT RUN P11            The core cuts an answer.\n"},
	} {
		var out strings.Builder

		if err := nameLeftOut(&out, asked.choice.leftOut(checksWithANeed())); err != nil {
			t.Fatal(err)
		}

		if done := len(asked.choice.apply(checksWithANeed())); done != asked.done || out.String() != asked.expected {
			t.Errorf("%+v does %d checks and says %q", asked.choice, done, out.String())
		}
	}
}
