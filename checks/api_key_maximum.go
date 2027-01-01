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
	keysPerUser = 50
	// freePlaces is how many keys are missing when several requests come at once.
	freePlaces      = 2
	tooManyKeysCode = "too_many_api_keys"
)

func apiKeyMaximum() []Check {
	return onEachDatabaseWithAPIKeys(
		Check{Says: "lets a user have 50 API keys that are not over", Rules: []string{"J10", "D6"}, Step: 10},
		limitsTheKeysOfAUser,
	)
}

func limitsTheKeysOfAUser(ctx context.Context, server apiKeyServer) error {
	seller, err := server.createKeyOwner(ctx, sellerRole)
	if err != nil {
		return err
	}

	const rounds = 5

	end := time.Now().Add(40 * time.Second).Truncate(time.Second)
	failures := []error{seller.requestKey(ctx, keyName, field("expiresAt", end.Format(time.RFC3339))).
		Is(http.StatusCreated)}

	for range keysPerUser - freePlaces - 1 {
		failures = append(failures, seller.requestKey(ctx, keyName).Is(http.StatusCreated))
	}

	for range rounds {
		failures = append(failures, seller.fillsFreePlacesAtOnce(ctx))
	}

	for range freePlaces {
		failures = append(failures, seller.requestKey(ctx, keyName).Is(http.StatusCreated))
	}

	failures = append(failures, seller.createsNoOtherKey(ctx))

	time.Sleep(time.Until(end.Add(time.Second)))

	return errors.Join(append(failures, seller.replacesAKey(ctx), server.letsAnotherUserHaveKeys(ctx))...)
}

// fillsFreePlacesAtOnce asks for many keys at once, then ends those that were created. A core that counts, then adds,
// creates too many. A core can answer 503 while the others hold the database.
func (o keyOwner) fillsFreePlacesAtOnce(ctx context.Context) error {
	answers := atOnce(8*freePlaces, func() api.Answer { return o.requestKey(ctx, keyName) })

	created, err := countOf(answers, http.StatusCreated, http.StatusConflict, http.StatusServiceUnavailable)
	if err == nil && created > freePlaces {
		err = fmt.Errorf("a user who has %d keys created %d more at once", keysPerUser-freePlaces, created)
	}

	failures := []error{err, checkEachWithStatus(answers, http.StatusConflict, hasTooManyKeys)}

	for _, answer := range answers {
		if answer.Status != http.StatusCreated {
			continue
		}

		var key newAPIKey

		failures = append(failures, answer.Read(http.StatusCreated, &key),
			o.send(ctx, http.MethodDelete, keys+"/"+key.ID, "").Is(http.StatusNoContent))
	}

	return errors.Join(failures...)
}

// replacesAKey fills the place of a key that is over, then the one of a key that the user ends.
func (o keyOwner) replacesAKey(ctx context.Context) error {
	last, err := o.createKey(ctx, keyName)

	return errors.Join(
		err,
		o.createsNoOtherKey(ctx),
		o.send(ctx, http.MethodDelete, keys+"/"+last.ID, "").Is(http.StatusNoContent),
		o.requestKey(ctx, keyName).Is(http.StatusCreated),
		o.createsNoOtherKey(ctx),
	)
}

func (s apiKeyServer) letsAnotherUserHaveKeys(ctx context.Context) error {
	_, _, err := s.createSellerWithKey(ctx)

	return err
}

func (o keyOwner) createsNoOtherKey(ctx context.Context) error {
	return hasTooManyKeys(o.requestKey(ctx, keyName))
}

func hasTooManyKeys(answer api.Answer) error {
	return answer.RefusesWith(http.StatusConflict, tooManyKeysCode)
}
