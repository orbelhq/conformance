// Package rules knows which rules of Orbel 4.0 this suite must check, and from which step of the construction.
package rules

import (
	_ "embed"
	"fmt"
	"strings"
)

// list has one line for each rule marked "Tests communs" in the rules of Orbel 4.0: its number, then its step.
//
//go:embed rules.txt
var list string

// Rule is one rule that this suite must check.
type Rule struct {
	Number string
	Step   int
}

// All gives every rule, in the order of the list.
func All() ([]Rule, error) {
	var all []Rule

	for line := range strings.Lines(list) {
		var rule Rule
		if _, err := fmt.Sscanf(line, "%s %d", &rule.Number, &rule.Step); err != nil {
			return nil, fmt.Errorf("rules.txt: %q is not a rule and its step: %w", line, err)
		}

		all = append(all, rule)
	}

	return all, nil
}
