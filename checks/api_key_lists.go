package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/orbelhq/conformance/databases"
)

func apiKeyLists() []Check {
	return []Check{
		{Says: "lists the API keys of the caller, page after page",
			Rules: []string{"J10", "H5"}, Step: 10, Run: onAPIKeyServer(nil, listsKeysOfTheCaller)},
		{Says: "writes the last use of an API key once per hour at most",
			Rules: []string{"J10"}, Step: 10, Run: onAPIKeyWitness(onPostgreSQLProject(writesTheLastUseOncePerHour))},
	}
}

// apiKeyView is one key, as its user sees it.
type apiKeyView struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	ExpiresAt  time.Time  `json:"expiresAt"`
	LastUsedAt *time.Time `json:"lastUsedAt"`
}

type apiKeyPage struct {
	Items      []apiKeyView `json:"items"`
	NextCursor *string      `json:"nextCursor"`
}

func (o keyOwner) keyPage(ctx context.Context, query url.Values) (apiKeyPage, error) {
	var page apiKeyPage

	err := o.send(ctx, http.MethodGet, keys+"?"+query.Encode(), "").Read(http.StatusOK, &page)

	return page, err
}

func listsKeysOfTheCaller(ctx context.Context, server apiKeyServer) error {
	seller, first, err := server.createSellerWithKey(ctx)
	if err != nil {
		return err
	}

	second, err := seller.createKey(ctx, "Télé-caisse n° 2")
	if err != nil {
		return err
	}

	stranger, strangerErr := server.createKeyOwner(ctx, sellerRole)

	page, err := stranger.keyPage(ctx, nil)
	if err == nil && len(page.Items) != 0 {
		err = fmt.Errorf("a user sees the keys of somebody else: %+v", page.Items)
	}

	return errors.Join(strangerErr, err, seller.seesOneByOne(ctx, first, second))
}

// seesOneByOne reads two pages of one key, which must show these two keys as they were created. Nobody used them.
func (o keyOwner) seesOneByOne(ctx context.Context, created ...newAPIKey) error {
	first, err := o.keyPage(ctx, url.Values{"limit": {"1"}})
	if err != nil {
		return err
	}

	if len(first.Items) != 1 || first.NextCursor == nil {
		return fmt.Errorf("the first page is %+v, expected one key and a next cursor", first)
	}

	second, err := o.keyPage(ctx, url.Values{"limit": {"1"}, "cursor": {*first.NextCursor}})
	if err != nil {
		return err
	}

	if second.NextCursor != nil {
		return fmt.Errorf("the last page has the cursor %q", *second.NextCursor)
	}

	shown := map[string]apiKeyView{}
	for _, one := range slices.Concat(first.Items, second.Items) {
		shown[one.ID] = one
	}

	for _, key := range created {
		one := shown[key.ID]
		if one.Name != key.Name || one.ExpiresAt.Sub(key.ExpiresAt).Abs() > time.Second || one.LastUsedAt != nil {
			return fmt.Errorf("the list shows %+v for the key %s, which ends at %s", one, key.ID, key.ExpiresAt)
		}
	}

	return nil
}

// writesTheLastUseOncePerHour runs a file of the witness that moves the last use 50 minutes back.
func writesTheLastUseOncePerHour(ctx context.Context, own project, database *databases.Database) error {
	return withAPIKeyServer(nil, func(ctx context.Context, server apiKeyServer) error {
		seller, key, err := server.createSellerWithKey(ctx)
		if err != nil {
			return err
		}

		use := func() error { return seller.opensProfileWith(ctx, key.Key) }
		age := func() error { return server.runSQLFile(ctx, database, "ages/last-uses.sql") }

		return errors.Join(
			use(), seller.wasLastUsed(ctx, 0),
			age(), use(), seller.wasLastUsed(ctx, 50*time.Minute),
			age(), use(), seller.wasLastUsed(ctx, 0),
		)
	})(ctx, own)
}

// wasLastUsed checks how long ago the only key of this user was used. The core can write it after its answer.
func (o keyOwner) wasLastUsed(ctx context.Context, ago time.Duration) error {
	time.Sleep(time.Second)

	return askUntilRight(ctx, func() error { return o.showsLastUse(ctx, ago) })
}

func (o keyOwner) showsLastUse(ctx context.Context, ago time.Duration) error {
	page, err := o.keyPage(ctx, nil)
	if err != nil {
		return err
	}

	if len(page.Items) != 1 {
		return fmt.Errorf("the list has %d keys, expected 1", len(page.Items))
	}

	if last := page.Items[0].LastUsedAt; last == nil || (time.Since(*last)-ago).Abs() > time.Minute {
		return fmt.Errorf("the last use is %v, expected %s ago", last, ago)
	}

	return nil
}
