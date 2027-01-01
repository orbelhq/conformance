package main

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/orbelhq/conformance/checks"
	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/program"
)

// TestMain makes the test its own witness: started as `program serve`, it is a server that keeps no rule.
// Its other commands do nothing, and say that all went well.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "serve" {
		serveNothing()
	}

	if len(os.Args) > 1 && !strings.HasPrefix(os.Args[1], "-") {
		os.Exit(0)
	}

	os.Exit(m.Run())
}

func serveNothing() {
	server := http.Server{
		Addr: "127.0.0.1:" + os.Getenv("PORT"),
		Handler: http.HandlerFunc(
			func(answer http.ResponseWriter, _ *http.Request) { answer.WriteHeader(http.StatusNoContent) },
		),
		ReadHeaderTimeout: time.Minute,
	}

	if server.ListenAndServe() != nil {
		os.Exit(1)
	}
}

func emptyWitness(t *testing.T) program.Program {
	t.Helper()

	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	directory := t.TempDir()
	if err = os.Symlink(self, filepath.Join(directory, "program")); err != nil {
		t.Fatal(err)
	}

	witness, err := program.New(directory, "")
	if err != nil {
		t.Fatal(err)
	}

	return witness
}

func TestNoCheckAcceptsAServerThatKeepsNoRule(t *testing.T) {
	t.Parallel()

	// This server does no work, and most checks wait for what never comes: more of them fit in the same time.
	const waitingAtOnce = 16

	results, err := run(t.Context(), emptyWitness(t), checks.All(), waitingAtOnce)
	if err != nil {
		t.Fatal(err)
	}

	for _, one := range results {
		if one.err == nil {
			t.Errorf("this check accepts anything: the core %s", one.check.Says)
		}

		// Such an error would hide a check that accepts anything.
		if errors.Is(one.err, databases.ErrDocker) {
			t.Errorf("this check was not tried: the core %s: %v", one.check.Says, one.err)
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
			{Says: "keeps its memory", Step: 9, Rules: []string{"M10"}, Limit: 11 * time.Minute, MeasuresMemory: true},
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
		{selection{step: 11, isWithoutMemory: true}, 2, "NOT RUN M10            The core keeps its memory.\n"},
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
