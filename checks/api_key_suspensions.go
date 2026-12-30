package checks

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/orbelhq/conformance/api"
)

func apiKeysOfSuspendedUsers() []Check {
	return onEachDatabaseWithAPIKeys(
		Check{Says: "ends the API keys of a user whom the project suspends, and the one that is created meanwhile",
			Rules: []string{"J8", "D6"}, Step: 10},
		endsKeysOfASuspendedUser,
	)
}

func endsKeysOfASuspendedUser(ctx context.Context, server apiKeyServer) error {
	suspended, key, err := server.createSellerWithKey(ctx)
	if err != nil {
		return err
	}

	other, otherKey, err := server.createSellerWithKey(ctx)
	if err != nil {
		return err
	}

	refused := suspended.suspend(ctx, `{"isRefused":true}`)
	stillOpens := suspended.opensProfileWith(ctx, key.Key)

	during := make(chan api.Answer, 1)

	go func() {
		time.Sleep(time.Second)

		during <- suspended.requestKey(ctx, keyName)
	}()

	failures := errors.Join(
		refused.RefusesWith(http.StatusConflict, "suspension_refused"),
		stillOpens,
		suspended.suspend(ctx, `{"seconds":2}`).Is(http.StatusNoContent),
		suspended.isRefusedWith(ctx, key.Key),
		suspended.doesNotKeep(ctx, <-during),
		other.opensProfileWith(ctx, otherKey.Key),
	)

	// The witness does not remember the suspension.
	again, err := suspended.signInAgain(ctx)
	if err != nil {
		return errors.Join(failures, err)
	}

	next, err := again.createKey(ctx, keyName)

	return errors.Join(failures, err, again.opensProfileWith(ctx, next.Key))
}

func (o keyOwner) suspend(ctx context.Context, body string) api.Answer {
	return o.send(ctx, http.MethodPost, users+"/"+o.id+"/suspend", body)
}

// doesNotKeep the key that was asked during the suspension: a core can refuse it, or end it.
func (o keyOwner) doesNotKeep(ctx context.Context, asked api.Answer) error {
	if _, err := countOf(
		[]api.Answer{asked},
		http.StatusCreated, http.StatusUnauthorized, http.StatusConflict, http.StatusServiceUnavailable,
	); err != nil || asked.Status != http.StatusCreated {
		return err
	}

	var created newAPIKey

	return errors.Join(asked.Read(http.StatusCreated, &created), o.isRefusedWith(ctx, created.Key))
}
