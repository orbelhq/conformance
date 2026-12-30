package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

func apiKeyEnds() []Check {
	return append([]Check{
		{Says: "gives an API key its name and an end, one year later unless its user says when",
			Rules: []string{"J10", "H13"}, Step: 10, Run: onAPIKeyServer(nil, givesKeysAnEnd)},
		{Says: "asks for a session of less than 10 minutes to create an API key, and on a route that says so",
			Rules: []string{"J11", "J30"}, Step: 10, Run: onAPIKeyWitness(onPostgreSQLProject(asksForARecentSession))},
	}, onEachDatabaseWithAPIKeys(
		Check{Says: "refuses an API key as soon as it ends, and no other one", Rules: []string{"J10", "D6"}, Step: 10},
		refusesEndedKeys,
	)...)
}

func givesKeysAnEnd(ctx context.Context, server apiKeyServer) error {
	seller, usual, err := server.createSellerWithKey(ctx)
	if err != nil {
		return err
	}

	tomorrow := time.Now().Add(24 * time.Hour).Truncate(time.Second)

	short, err := seller.createKey(ctx, keyName, field("expiresAt", tomorrow.Format(time.RFC3339)))
	if err != nil {
		return err
	}

	// A year has 365 days, or 366.
	days := time.Until(usual.ExpiresAt).Round(time.Hour).Hours() / 24
	if days < 365 || days > 366 {
		return fmt.Errorf("the key ends at %s, expected one year from now", usual.ExpiresAt)
	}

	if short.ExpiresAt.Sub(tomorrow).Abs() > time.Second {
		return fmt.Errorf("the key ends at %s, expected %s", short.ExpiresAt, tomorrow)
	}

	return errors.Join(
		isUUIDVersion7(usual.ID),
		seller.send(ctx, http.MethodPost, keys, "{}").Blames("name: required"),
		seller.requestKey(ctx, "").Blames("name: wrong_length"),
		seller.requestKey(ctx, strings.Repeat("é", 100)).Is(http.StatusCreated),
		seller.requestKey(ctx, strings.Repeat("é", 101)).Blames("name: wrong_length"),
		seller.requestKey(ctx, keyName, endsIn(-time.Minute)).Is(http.StatusUnprocessableEntity),
		seller.requestKey(ctx, keyName, endsIn(364*24*time.Hour)).Is(http.StatusCreated),
		seller.requestKey(ctx, keyName, endsIn(367*24*time.Hour)).Is(http.StatusUnprocessableEntity),
	)
}

// endsIn writes the end of a key, counted from now.
func endsIn(delay time.Duration) string {
	return field("expiresAt", time.Now().Add(delay).Format(time.RFC3339))
}

func refusesEndedKeys(ctx context.Context, server apiKeyServer) error {
	seller, key, err := server.createSellerWithKey(ctx)
	if err != nil {
		return err
	}

	kept, err := seller.createKey(ctx, keyName)
	if err != nil {
		return err
	}

	other, otherKey, err := server.createSellerWithKey(ctx)
	address := keys + "/" + key.ID

	return errors.Join(
		err,
		seller.refusesAKeyAfterItsEnd(ctx),
		other.send(ctx, http.MethodDelete, address, "").RefusesWith(http.StatusNotFound, "api_key_not_found"),
		seller.opensProfileWith(ctx, key.Key),
		seller.send(ctx, http.MethodDelete, address, "").Is(http.StatusNoContent),
		seller.isRefusedWith(ctx, key.Key),
		seller.opensProfileWith(ctx, kept.Key),
		seller.send(ctx, http.MethodPost, revokeAllKeys, "").Is(http.StatusNoContent),
		seller.isRefusedWith(ctx, kept.Key),
		other.opensProfileWith(ctx, otherKey.Key),
	)
}

// refusesAKeyAfterItsEnd creates a key for about 10 seconds.
func (o keyOwner) refusesAKeyAfterItsEnd(ctx context.Context) error {
	end := time.Now().Add(10 * time.Second).Truncate(time.Second)

	short, err := o.createKey(ctx, keyName, field("expiresAt", end.Format(time.RFC3339)))
	if err != nil {
		return err
	}

	if err := o.opensProfileWith(ctx, short.Key); err != nil {
		return err
	}

	time.Sleep(time.Until(end.Add(time.Second)))

	return o.isRefusedWith(ctx, short.Key)
}
