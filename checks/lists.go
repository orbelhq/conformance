package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"

	"github.com/orbelhq/conformance/api"
)

type parcelPage struct {
	Items      []parcelView `json:"items"`
	NextCursor *string      `json:"nextCursor"`
}

func lists() []Check {
	return []Check{
		{Says: "gives 20 items without a limit, and 100 at most", Rules: []string{"H5", "H4"}, Step: 4, Run: limitsAPage},
		{Says: "gives each item once, page after page, when many have the same value", Rules: []string{"H5"}, Step: 4, Run: givesEqualValuesOnce},
		{Says: "goes on after the last item that was seen, whatever was added since", Rules: []string{"H5"}, Step: 4, Run: ignoresWhatWasAdded},
		{Says: "refuses a sort and a filter that nobody declared", Rules: []string{"H5"}, Step: 4, Run: refusesAnotherSort},
		{Says: "refuses an unreadable cursor", Rules: []string{"H5", "H25"}, Step: 4, Run: refusesAnUnreadableCursor},
		{Says: "sorts a text letter by letter, capitals and accents included", Rules: []string{"D10"}, Step: 4, Run: sortsByCharacter},
		{Says: "compares a text letter by letter, capitals and accents included", Rules: []string{"D10"}, Step: 4, Run: comparesByCharacter},
	}
}

// registerParcels registers parcels of a sender that nobody else uses, and gives its name.
func registerParcels(ctx context.Context, client api.Client, labels []string) (string, error) {
	sender := randomText()

	for number, label := range labels {
		body := parcelBodyOf(sender, label, fmt.Sprintf(`"priority":%d`, number%3))
		if err := client.Post(ctx, parcels, body).Is(http.StatusCreated); err != nil {
			return "", err
		}
	}

	return sender, nil
}

func parcelBodyOf(sender, label, more string) string {
	return "{" + field("trackingNumber", randomText()) + "," + field("sender", sender) + "," + field("label", label) + "," + more + "}"
}

func pageOf(ctx context.Context, client api.Client, query url.Values) (parcelPage, error) {
	var page parcelPage

	err := client.Get(ctx, parcels+"?"+query.Encode()).Read(http.StatusOK, &page)

	return page, err
}

func limitsAPage(ctx context.Context, witness Witness) error {
	sender, err := registerParcels(ctx, witness.API(), slices.Repeat([]string{"Books"}, 21))
	if err != nil {
		return err
	}

	page, err := pageOf(ctx, witness.API(), url.Values{"sender": {sender}})
	if err != nil {
		return err
	}

	if len(page.Items) != 20 || page.NextCursor == nil {
		return fmt.Errorf("%d items and the cursor %v, expected 20 and a next one", len(page.Items), page.NextCursor)
	}

	page, err = pageOf(ctx, witness.API(), url.Values{"sender": {sender}, "limit": {"100"}})
	if err != nil {
		return err
	}

	if len(page.Items) != 21 || page.NextCursor != nil {
		return fmt.Errorf("%d items with a limit of 100, expected 21 and no next cursor", len(page.Items))
	}

	return witness.API().Get(ctx, parcels+"?limit=101&sender="+sender).Blames("limit: out_of_range")
}

func givesEqualValuesOnce(ctx context.Context, witness Witness) error {
	sender, err := registerParcels(ctx, witness.API(), slices.Repeat([]string{"Books"}, 11))
	if err != nil {
		return err
	}

	return checkEach(map[string]string{"up": "priority", "down": "-priority", "newest": "-registeredAt", "oldest": "registeredAt"}, func(sort string) error {
		found, err := readEveryPage(ctx, witness.API(), url.Values{"sender": {sender}, "sort": {sort}, "limit": {"2"}})
		if err != nil {
			return err
		}

		return areCompleteAndOrdered(found, sort)
	})
}

// readEveryPage reads every page.
func readEveryPage(ctx context.Context, client api.Client, query url.Values) ([]parcelView, error) {
	var found []parcelView

	for range 20 {
		page, err := pageOf(ctx, client, query)
		if err != nil {
			return nil, err
		}

		found = append(found, page.Items...)

		if page.NextCursor == nil {
			return found, nil
		}

		query.Set("cursor", *page.NextCursor)
	}

	return nil, fmt.Errorf("the pages never end: %d items", len(found))
}

func areCompleteAndOrdered(found []parcelView, sort string) error {
	seen := map[string]bool{}
	priorities := make([]int, 0, len(found))
	instants := make([]string, 0, len(found))

	for _, parcel := range found {
		seen[parcel.ID] = true

		priorities = append(priorities, parcel.Priority)
		instants = append(instants, parcel.RegisteredAt)
	}

	if len(found) != 11 || len(seen) != 11 {
		return fmt.Errorf("%d items and %d different ones, expected 11", len(found), len(seen))
	}

	ordered := map[string]func() bool{
		"priority": func() bool { return slices.IsSorted(priorities) },
		"-priority": func() bool {
			slices.Reverse(priorities)

			return slices.IsSorted(priorities)
		},
		"registeredAt": func() bool { return slices.IsSorted(instants) },
		"-registeredAt": func() bool {
			slices.Reverse(instants)

			return slices.IsSorted(instants)
		},
	}
	if !ordered[sort]() {
		return fmt.Errorf("the items do not follow %s: %v %v", sort, priorities, instants)
	}

	return nil
}

func ignoresWhatWasAdded(ctx context.Context, witness Witness) error {
	sender, err := registerParcels(ctx, witness.API(), []string{"1", "2", "3", "4"})
	if err != nil {
		return err
	}

	first, err := pageOf(ctx, witness.API(), url.Values{"sender": {sender}, "limit": {"2"}})
	if err != nil {
		return err
	}

	if first.NextCursor == nil {
		return errors.New("no next cursor after 2 items of 4")
	}

	err = witness.API().Post(ctx, parcels, parcelBodyOf(sender, "5", `"priority":1`)).Is(http.StatusCreated)
	if err != nil {
		return err
	}

	next, err := pageOf(ctx, witness.API(), url.Values{"sender": {sender}, "limit": {"2"}, "cursor": {*first.NextCursor}})
	if err != nil {
		return err
	}

	if found := labelsOf(next.Items); !slices.Equal(found, []string{"2", "1"}) {
		return fmt.Errorf("the second page has %q, expected 2 and 1", found)
	}

	return nil
}

func labelsOf(found []parcelView) []string {
	labels := make([]string, 0, len(found))
	for _, parcel := range found {
		labels = append(labels, parcel.Label)
	}

	return labels
}

func refusesAnotherSort(ctx context.Context, witness Witness) error {
	for query, fault := range map[string]string{"sort=grams": "sort: unknown_choice", "label=Books": "label: unknown_field"} {
		if err := witness.API().Get(ctx, parcels+"?sender=Ada&"+query).Blames(fault); err != nil {
			return err
		}
	}

	return nil
}

func refusesAnUnreadableCursor(ctx context.Context, witness Witness) error {
	return witness.API().Get(ctx, parcels+"?sender=Ada&cursor=not-a-cursor").RefusesWith(http.StatusUnprocessableEntity, "invalid_cursor")
}

func sortsByCharacter(ctx context.Context, witness Witness) error {
	sender, err := registerParcels(ctx, witness.API(), []string{"éclair", "apple", "Zebra", "eclair", "a b", "ab", "Éclair"})
	if err != nil {
		return err
	}

	found, err := readEveryPage(ctx, witness.API(), url.Values{"sender": {sender}, "sort": {"label"}, "limit": {"3"}})
	if err != nil {
		return err
	}

	expected := []string{"Zebra", "a b", "ab", "apple", "eclair", "Éclair", "éclair"}
	if labels := labelsOf(found); !slices.Equal(labels, expected) {
		return fmt.Errorf("the order is %q, expected %q", labels, expected)
	}

	return nil
}

func comparesByCharacter(ctx context.Context, witness Witness) error {
	base := randomText()

	for _, sender := range []string{base + "é", base + "e", base + "É", base + "E", base + "e "} {
		if err := witness.API().Post(ctx, parcels, parcelBodyOf(sender, "Books", `"priority":1`)).Is(http.StatusCreated); err != nil {
			return err
		}
	}

	page, err := pageOf(ctx, witness.API(), url.Values{"sender": {base + "e"}})
	if err != nil {
		return err
	}

	if len(page.Items) != 1 {
		return fmt.Errorf("%d parcels have the sender %q, expected 1", len(page.Items), base+"e")
	}

	return nil
}
