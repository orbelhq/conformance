package main

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/orbelhq/conformance/checks"
)

// shard is one part of the checks, for one machine of several. It is written 1/2, and the first is 1. Without a number,
// it is all the checks.
type shard struct{ number, count int }

func (s shard) String() string { return fmt.Sprintf("%d/%d", s.number, s.count) }

// Set reads the option of the command.
func (s *shard) Set(written string) error {
	before, after, _ := strings.Cut(written, "/")

	number, numberErr := strconv.Atoi(before)
	count, countErr := strconv.Atoi(after)

	if numberErr != nil || countErr != nil || number < 1 || number > count {
		return errors.New("write the number of the part and how many parts there are, such as 1/2 or 2/2")
	}

	*s = shard{number, count}

	return nil
}

// pick gives the checks of this part, in the order of the suite. It deals them like cards, the longest limit first.
func (s shard) pick(all []checks.Check) []checks.Check {
	if s == (shard{}) {
		return all
	}

	places := make([]int, len(all))
	for place := range places {
		places[place] = place
	}

	slices.SortStableFunc(places, func(one, other int) int { return cmp.Compare(all[other].Limit, all[one].Limit) })

	var dealt []int

	for turn, place := range places {
		if turn%s.count == s.number-1 {
			dealt = append(dealt, place)
		}
	}

	slices.Sort(dealt)

	picked := make([]checks.Check, 0, len(dealt))
	for _, place := range dealt {
		picked = append(picked, all[place])
	}

	return picked
}
