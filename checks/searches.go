package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/orbelhq/conformance/api"
)

func searches() []Check {
	return []Check{
		{Says: "finds a text without its capitals and its accents",
			Rules: []string{"D9", "E12"}, Step: 4, Run: ignoresCaseAndAccents},
		{Says: "goes on with the cursor of the body in a search",
			Rules: []string{"E12", "H5"}, Step: 4, Run: turnsThePagesOfASearch},
		{Says: "refuses a filter of a search in the address",
			Rules: []string{"E12"}, Step: 4, Run: refusesASearchInTheAddress},
	}
}

// search is what a person types, and the labels that it finds.
type search struct {
	asked string
	finds []string
}

func ignoresCaseAndAccents(ctx context.Context, witness Witness) error {
	sender, err := registerParcels(ctx, witness.API(), []string{"Zoé's 100% cotton", "ZOE_2", "Bob"})
	if err != nil {
		return err
	}

	return checkEach(map[string]search{
		"no accent":        {"zoe", []string{"ZOE_2", "Zoé's 100% cotton"}},
		"accent, capitals": {"ZOÉ", []string{"ZOE_2", "Zoé's 100% cotton"}},
		"middle of a word": {"otto", []string{"Zoé's 100% cotton"}},
		"nothing":          {"ada", nil},
		"every letter":     {"b%b", nil},
		"any letter":       {"b_b", nil},
		"only a sign":      {"%", nil},
	}, func(expected search) error {
		return expected.check(ctx, witness.API(), sender)
	})
}

func (s search) check(ctx context.Context, client api.Client, sender string) error {
	var page parcelPage

	answer := client.Post(ctx, parcels+"/search", "{"+field("sender", sender)+","+field("label", s.asked)+"}")
	if err := answer.Read(http.StatusOK, &page); err != nil {
		return err
	}

	found := labelsOf(page.Items)
	slices.Sort(found)

	if !slices.Equal(found, s.finds) {
		return fmt.Errorf("%q finds %q, expected %q", s.asked, found, s.finds)
	}

	return nil
}

func turnsThePagesOfASearch(ctx context.Context, witness Witness) error {
	sender, err := registerParcels(ctx, witness.API(), []string{"b", "a", "c"})
	if err != nil {
		return err
	}

	body := "{" + field("sender", sender) + `,"limit":2`

	var first, second parcelPage
	if err := witness.API().Post(ctx, parcels+"/search", body+"}").Read(http.StatusOK, &first); err != nil {
		return err
	}

	if first.NextCursor == nil {
		return errors.New("no next cursor after 2 items of 3")
	}

	answer := witness.API().Post(ctx, parcels+"/search", body+","+field("cursor", *first.NextCursor)+"}")
	if err := answer.Read(http.StatusOK, &second); err != nil {
		return err
	}

	if found := labelsOf(append(first.Items, second.Items...)); !slices.Equal(found, []string{"a", "b", "c"}) {
		return fmt.Errorf("the two pages have %q, expected a, b, c", found)
	}

	return nil
}

func refusesASearchInTheAddress(ctx context.Context, witness Witness) error {
	return witness.API().Post(ctx, parcels+"/search?label=zoe", `{"sender":"Ada"}`).Blames("label: unknown_field")
}
