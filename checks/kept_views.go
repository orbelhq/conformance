package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/orbelhq/conformance/program"
)

type describedPrice struct {
	priceView

	Description string `json:"description"`
}

func keptViews() []Check {
	rules := []string{"R4"}

	return slices.Concat(
		onEachCacheStore(Check{Says: "keeps a list of views, and gives the same list back", Rules: rules, Step: 7},
			keepsAList),
		onEachCacheStore(Check{Says: "keeps a page of views, and gives it back with its cursor", Rules: rules, Step: 7},
			keepsAPage),
		onEachCacheStore(Check{Says: "reads again what another view kept under the same name", Rules: rules, Step: 7},
			readsAgainWhatAnotherViewKept),
		[]Check{
			{Says: "refuses to keep an answer for zero seconds and for 400 days",
				Rules: rules, Step: 7, Run: onPriceServer(nil, refusesADurationOutOfItsLimits)},
			{Says: "refuses to keep what is not a view, and names it",
				Rules: rules, Step: 7, Run: onWitnessIn("cache/faults/kept-text", refusesToKeepAText)},
			{Says: "neither reads the cache nor fills it on the route of the replica",
				Rules: rules, Step: 7, Run: onCacheWitness(onSQLiteProject(withSQLiteReplica(
					program.Settings{"CACHE_STORE": "database"}, readsTheReplicaWithoutTheCache,
				)))},
		},
	)
}

func keepsAList(ctx context.Context, server priceServer) error {
	address, err := server.createPrice(ctx)
	if err != nil {
		return err
	}

	var first, second struct {
		Prices []priceView `json:"prices"`
	}

	err = errors.Join(
		server.client.Get(ctx, address+"/listed-readings").Read(http.StatusOK, &first),
		server.client.Get(ctx, address+"/listed-readings").Read(http.StatusOK, &second),
	)
	if err != nil {
		return err
	}

	if len(first.Prices) != 2 || first.Prices[0].Reading == first.Prices[1].Reading {
		return fmt.Errorf("the list holds %v, expected two readings of the price", first.Prices)
	}

	if !slices.Equal(first.Prices, second.Prices) {
		return fmt.Errorf("the cache had to keep the list %v, and gave %v", first.Prices, second.Prices)
	}

	return nil
}

// keepsAPage changes a price between two readings: a page that comes from the cache still shows the old one.
func keepsAPage(ctx context.Context, server priceServer) error {
	for _, amount := range []string{"1", "2"} {
		if err := server.client.Post(ctx, prices, `{"amount":`+amount+`}`).Is(http.StatusCreated); err != nil {
			return err
		}
	}

	first, err := server.readPage(ctx, prices+"?limit=1")
	if err != nil {
		return err
	}

	if len(first.Items) != 1 || first.Items[0].Amount != 1 || first.NextCursor == "" {
		return fmt.Errorf("the first page is %+v, expected the price of 1 and a cursor", first)
	}

	changed := server.client.Post(ctx, prices+"/"+first.Items[0].ID+"/changes", `{"amount":3}`)

	kept, err := server.readPage(ctx, prices+"?limit=1")
	if err = errors.Join(changed.Is(http.StatusNoContent), err); err != nil {
		return err
	}

	if !slices.Equal(kept.Items, first.Items) || kept.NextCursor != first.NextCursor {
		return fmt.Errorf("the cache had to keep the page %+v, and gave %+v", first, kept)
	}

	return nil
}

type pricePage struct {
	Items      []priceView `json:"items"`
	NextCursor string      `json:"nextCursor"`
}

func (s priceServer) readPage(ctx context.Context, address string) (pricePage, error) {
	var page pricePage

	err := s.client.Get(ctx, address).Read(http.StatusOK, &page)

	return page, err
}

// readsAgainWhatAnotherViewKept reads in both directions: a described price has each field of a plain one.
func readsAgainWhatAnotherViewKept(ctx context.Context, server priceServer) error {
	address, err := server.createPrice(ctx)
	if err != nil {
		return err
	}

	plain, err := server.read(ctx, address+"/plain-readings")
	if err != nil {
		return err
	}

	var described describedPrice

	err = server.client.Get(ctx, address+"/described-readings").Read(http.StatusOK, &described)
	if err != nil {
		return err
	}

	if described.Reading == plain.Reading || described.Amount != 5 || described.Description != "described" {
		return fmt.Errorf("the answer is %+v, expected a new reading of the price, with its description", described)
	}

	if err = server.keeps(ctx, address+"/described-readings"); err != nil {
		return err
	}

	again, err := server.read(ctx, address+"/plain-readings")
	if err == nil && again.Reading == described.Reading {
		err = errors.New("the plain view shows what the cache kept of the described one")
	}

	return err
}
