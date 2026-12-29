package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/orbelhq/conformance/api"
)

const (
	parcelCounts       = "/v1/parcel-counts"
	steadyParcelCounts = "/v1/steady-parcel-counts"
	// between is the time from the first count to the second one: a parcel comes in the middle.
	between = 2 * time.Second
)

func isolation() []Check {
	return []Check{
		{Says: "sees in a read what others stored a moment ago", Rules: []string{"T14", "T9"}, Step: 4, Run: countsTwice(parcelCounts, 1)},
		{Says: "sees one moment in a read whose route asks for it", Rules: []string{"T14"}, Step: 4, Run: countsTwice(steadyParcelCounts, 0)},
		{Says: "does two writes one after the other when their route asks for it", Rules: []string{"T14", "T11"}, Step: 4, Run: keepsOneOpen},
	}
}

// countsTwice stores a parcel between two counts of the same request, and expects the second one to have this many more.
func countsTwice(path string, more int) func(context.Context, Bench) error {
	return func(ctx context.Context, bench Bench) error {
		sender := newNumber()
		if _, err := registerFor(ctx, bench.API(), sender); err != nil {
			return err
		}

		answered := make(chan api.Answer, 1)
		go func() { answered <- bench.API().Get(ctx, path+"?seconds=2&sender="+sender) }()

		time.Sleep(between / 2)

		_, stored := registerFor(ctx, bench.API(), sender)
		answer := <-answered

		var counts struct{ First, Second int }
		if err := errors.Join(stored, answer.Read(http.StatusOK, &counts)); err != nil {
			return err
		}

		if counts.First != 1 || counts.Second != 1+more {
			return answer.Wrong("expected 1, then %d", 1+more)
		}

		return nil
	}
}

func registerFor(ctx context.Context, client api.Client, sender string) (string, error) {
	var parcel parcelView

	err := client.Post(ctx, parcels, aParcelOf(sender, "Books", `"priority":1`)).Read(http.StatusCreated, &parcel)

	return parcels + "/" + parcel.ID, err
}

// keepsOneOpen closes the two last parcels of a sender at once. Each action first reads that the other one is open.
func keepsOneOpen(ctx context.Context, bench Bench) error {
	sender := newNumber()

	first, firstError := registerFor(ctx, bench.API(), sender)
	second, secondError := registerFor(ctx, bench.API(), sender)

	if err := errors.Join(firstError, secondError); err != nil {
		return err
	}

	addresses := make(chan string, 2)
	addresses <- first
	addresses <- second

	answers := atOnce(2, func() api.Answer {
		return bench.API().Post(ctx, <-addresses+"/careful-closings", `{"seconds":1}`)
	})

	closed, err := countOf(answers, http.StatusNoContent, http.StatusConflict, http.StatusServiceUnavailable)
	if err == nil && closed != 1 {
		err = fmt.Errorf("%d of the two last parcels were closed, expected 1", closed)
	}

	return err
}
