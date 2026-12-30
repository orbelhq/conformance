package checks

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/orbelhq/conformance/api"
)

type parcelPage struct {
	Items      []parcelView `json:"items"`
	NextCursor *string      `json:"nextCursor"`
}

// nextMillisecond separates two parcels: neither their moment nor their identifier orders those of one millisecond.
const nextMillisecond = 2 * time.Millisecond

// registerParcels registers parcels of a sender that nobody else uses, and gives its name.
func registerParcels(ctx context.Context, client api.Client, labels []string) (string, error) {
	sender := randomText()

	for number, label := range labels {
		body := parcelBodyOf(sender, label, fmt.Sprintf(`"priority":%d`, number%3))
		if err := client.Post(ctx, parcels, body).Is(http.StatusCreated); err != nil {
			return "", err
		}

		time.Sleep(nextMillisecond)
	}

	return sender, nil
}

func parcelBodyOf(sender, label, more string) string {
	fields := []string{field("trackingNumber", randomText()), field("sender", sender), field("label", label), more}

	return "{" + strings.Join(fields, ",") + "}"
}

func pageOf(ctx context.Context, client api.Client, query url.Values) (parcelPage, error) {
	var page parcelPage

	err := client.Get(ctx, parcels+"?"+query.Encode()).Read(http.StatusOK, &page)

	return page, err
}

// readEveryPage follows the cursors, and stops after 20 pages: a wrong cursor must not turn for ever.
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

func labelsOf(found []parcelView) []string {
	labels := make([]string, 0, len(found))
	for _, parcel := range found {
		labels = append(labels, parcel.Label)
	}

	return labels
}
