// Package commonpasswords holds the common passwords that each core must refuse.
package commonpasswords

import (
	_ "embed"
	"strings"
)

// list has the passwords of 12 to 128 characters that are in the list of the NCSC. The shorter ones are refused for
// their length.
//
//go:embed list.txt
var list string

// All gives each password of the list.
func All() []string {
	return strings.Split(strings.TrimSuffix(list, "\n"), "\n")
}
