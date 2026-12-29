package checks_test

import (
	"slices"
	"testing"

	"github.com/orbelhq/conformance/checks"
	"github.com/orbelhq/conformance/rules"
)

// reached is the last step whose rules all have a check. It only goes up.
const reached = 3

func allRules(t *testing.T) []rules.Rule {
	t.Helper()

	all, err := rules.All()
	if err != nil {
		t.Fatal(err)
	}

	return all
}

func TestEveryRuleOfTheReachedStepsHasACheck(t *testing.T) {
	t.Parallel()

	var checked []string
	for _, check := range checks.All() {
		checked = append(checked, check.Rules...)
	}

	for _, rule := range allRules(t) {
		if rule.Step <= reached && !slices.Contains(checked, rule.Number) {
			t.Errorf("%s, of the step %d, has no check", rule.Number, rule.Step)
		}
	}
}

func TestEveryCheckNamesRulesThatExist(t *testing.T) {
	t.Parallel()

	var known []string
	for _, rule := range allRules(t) {
		known = append(known, rule.Number)
	}

	for _, check := range checks.All() {
		if len(check.Rules) == 0 {
			t.Errorf("no rule asks for this: the core %s", check.Says)
		}

		unknown := slices.DeleteFunc(
			slices.Clone(check.Rules),
			func(number string) bool { return slices.Contains(known, number) },
		)
		if len(unknown) > 0 {
			t.Errorf("%v are not rules that this suite checks: the core %s", unknown, check.Says)
		}
	}
}

func TestTwoChecksNeverSayTheSame(t *testing.T) {
	t.Parallel()

	said := map[string]bool{}

	for _, check := range checks.All() {
		if said[check.Says] {
			t.Errorf("two checks say: the core %s", check.Says)
		}

		said[check.Says] = true
	}
}
