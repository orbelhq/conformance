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
	"github.com/orbelhq/conformance/program"
)

// TestMain makes the test its own witness: started as `program serve`, it is a server that keeps no rule.
// Its other words do nothing, and say that all went well.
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
		Addr:              "127.0.0.1:" + os.Getenv("PORT"),
		Handler:           http.HandlerFunc(func(answer http.ResponseWriter, _ *http.Request) { answer.WriteHeader(http.StatusNoContent) }),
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
	if err := os.Symlink(self, filepath.Join(directory, "program")); err != nil {
		t.Fatal(err)
	}

	return program.Program{Directory: directory}
}

func TestNoCheckAcceptsAServerThatKeepsNoRule(t *testing.T) {
	t.Parallel()

	results, err := run(t.Context(), emptyWitness(t), checks.All())
	if err != nil {
		t.Fatal(err)
	}

	for _, one := range results {
		if one.err == nil {
			t.Errorf("this check accepts anything: the core %s", one.check.Says)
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

func TestChoosesByStepAndByRule(t *testing.T) {
	t.Parallel()

	all := func() []checks.Check {
		return []checks.Check{{Step: 3, Rules: []string{"H6"}}, {Step: 3, Rules: []string{"H8"}}, {Step: 4, Rules: []string{"H6"}}}
	}

	for _, asked := range []struct {
		step     int
		rule     string
		expected int
	}{{2, "", 0}, {3, "", 2}, {4, "", 3}, {4, "H6", 2}, {3, "H6", 1}} {
		if found := len(choose(all(), asked.step, asked.rule)); found != asked.expected {
			t.Errorf("the step %d and the rule %q give %d checks, expected %d", asked.step, asked.rule, found, asked.expected)
		}
	}
}
