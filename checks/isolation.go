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
	parcelCounts           = "/v1/parcel-counts"
	repeatableParcelCounts = "/v1/repeatable-parcel-counts"
	// countInterval is the time from the first count to the second one: a parcel comes in the middle.
	countInterval = 2 * time.Second
)

func isolation() []Check {
	return []Check{
		{Says: "sees in a read what others stored a moment ago",
			Rules: []string{"T14", "T9"}, Step: 4, Run: countsTwice(parcelCounts, 1)},
		{Says: "sees one moment in a read whose route asks for it",
			Rules: []string{"T14"}, Step: 4, Run: countsTwice(repeatableParcelCounts, 0)},
		{Says: "does two writes one after the other when their route asks for it",
			Rules: []string{"T14", "T11"}, Step: 4, Run: keepsOneParcelOpen},
	}
}

// countsTwice stores a parcel between two counts of the same request, and expects the second one to have this many
// more.
func countsTwice(path string, more int) func(context.Context, Witness) error {
	return func(ctx context.Context, witness Witness) error {
		for range 5 {
			seen, err := countBeforeAndAfter(ctx, witness.API(), path)
			if err != nil {
				return err
			}

			if !seen.isInTime {
				continue
			}

			if seen.Second != seen.First+more {
				return fmt.Errorf("%s counted %d, then %d, expected %d more", path, seen.First, seen.Second, more)
			}

			return nil
		}

		return errors.New("this machine is too slow: no parcel was stored between two counts")
	}
}

type parcelCountPair struct {
	First, Second int
	// isInTime is true when the parcel was surely stored after the first count, and before the second one.
	isInTime bool
}

func countBeforeAndAfter(ctx context.Context, client api.Client, path string) (parcelCountPair, error) {
	sender := randomText()
	if _, err := registerParcelOf(ctx, client, sender); err != nil {
		return parcelCountPair{}, err
	}

	started := time.Now()

	answered := make(chan api.Answer, 1)
	go func() { answered <- client.Get(ctx, path+"?seconds=2&sender="+sender) }()

	time.Sleep(countInterval / 2)

	_, stored := registerParcelOf(ctx, client, sender)
	spent := time.Since(started)

	var seen parcelCountPair

	err := errors.Join(stored, (<-answered).Read(http.StatusOK, &seen))
	seen.isInTime = spent < countInterval && seen.First == 1

	return seen, err
}

func registerParcelOf(ctx context.Context, client api.Client, sender string) (string, error) {
	var parcel parcelView

	err := client.Post(ctx, parcels, parcelBodyOf(sender, "Books", `"priority":1`)).Read(http.StatusCreated, &parcel)

	return parcels + "/" + parcel.ID, err
}

// keepsOneParcelOpen closes the two last parcels of a sender at once. Each action first reads that the other one is
// open.
func keepsOneParcelOpen(ctx context.Context, witness Witness) error {
	sender := randomText()

	first, firstError := registerParcelOf(ctx, witness.API(), sender)
	second, secondError := registerParcelOf(ctx, witness.API(), sender)

	if err := errors.Join(firstError, secondError); err != nil {
		return err
	}

	addresses := make(chan string, 2)
	addresses <- first
	addresses <- second

	answers := atOnce(2, func() api.Answer {
		return witness.API().Post(ctx, <-addresses+"/serializable-closings", `{"seconds":1}`)
	})

	closed, err := countOf(answers, http.StatusNoContent, http.StatusConflict, http.StatusServiceUnavailable)
	if err == nil && closed != 1 {
		err = fmt.Errorf("%d of the two last parcels were closed, expected 1", closed)
	}

	return err
}
