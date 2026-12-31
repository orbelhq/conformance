package main

import (
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/orbelhq/conformance/checks"
)

func TestShardsTogetherGiveEachCheckOnce(t *testing.T) {
	t.Parallel()

	splitsWithoutLoss(t, selection{step: lastStep, hasContainer: true})
	splitsWithoutLoss(t, selection{step: lastStep, hasContainer: true, isWithoutAuth: true})
	splitsWithoutLoss(t, selection{fromStep: 11, step: 11, isShort: true})
}

func splitsWithoutLoss(t *testing.T, chosen selection) {
	t.Helper()

	expected := sorted(saysOf(chosen.apply(checks.All())))

	for count := 1; count <= 5; count++ {
		if found := sorted(saysOfTheParts(chosen, count)); !slices.Equal(found, expected) {
			t.Errorf("%d parts give %d checks, expected these %d, once each", count, len(found), len(expected))
		}
	}
}

func saysOfTheParts(chosen selection, count int) []string {
	var says []string

	for number := 1; number <= count; number++ {
		chosen.shard = shard{number, count}
		says = append(says, saysOf(chosen.apply(checks.All()))...)
	}

	return says
}

func saysOf(chosen []checks.Check) []string {
	says := make([]string, 0, len(chosen))
	for _, check := range chosen {
		says = append(says, check.Says)
	}

	return says
}

func sorted(says []string) []string {
	slices.Sort(says)

	return says
}

func TestSpreadsTheLongChecksAndKeepsTheOrder(t *testing.T) {
	t.Parallel()

	all := []checks.Check{
		{Says: "is not chosen", Step: 2, Limit: 9 * time.Minute},
		{Says: "waits long", Step: 3, Limit: 4 * time.Minute},
		{Says: "is fast", Step: 3},
		{Says: "waits longer", Step: 3, Limit: 5 * time.Minute},
		{Says: "is fast too", Step: 3},
	}

	for number, expected := range map[int][]string{
		1: {"is fast", "waits longer"}, 2: {"waits long", "is fast too"},
	} {
		chosen := selection{fromStep: 3, step: 3, shard: shard{number, 2}}
		if found := saysOf(chosen.apply(slices.Clone(all))); !slices.Equal(found, expected) {
			t.Errorf("the part %d of 2 has %q, expected %q", number, found, expected)
		}
	}
}

func TestReadsAShard(t *testing.T) {
	t.Parallel()

	var read shard
	if err := read.Set("2/3"); err != nil || read != (shard{2, 3}) || read.String() != "2/3" {
		t.Errorf("2/3 gives %s, with the error %v", read, err)
	}

	for _, wrong := range []string{"", "2", "0/2", "3/2", "1/0", "-1/2", "1/2/3", "a/b", "1/2x", " 1/2"} {
		if err := new(shard).Set(wrong); err == nil || !strings.Contains(err.Error(), "such as 1/2") {
			t.Errorf("the shard %q gives the error %v", wrong, err)
		}
	}
}

func TestAPartWithoutACheckIsEmpty(t *testing.T) {
	t.Parallel()

	for _, part := range []shard{{3, 3}, {3, math.MaxInt}} {
		if found := part.pick(make([]checks.Check, 2)); len(found) != 0 {
			t.Errorf("the part %s of two checks has %d checks", part, len(found))
		}
	}
}
