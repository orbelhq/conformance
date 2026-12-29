package checks

import (
	"context"
	"fmt"
	"net/http"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

func idempotency() []Check {
	return []Check{
		{Says: "does once a request that comes twice with the same key",
			Rules: []string{"H10", "T2"}, Step: 4, Run: registersOnce},
		{Says: "makes the second request wait for the answer of the first",
			Rules: []string{"H10"}, Step: 4, Run: onServer(nil, waitsForTheFirst)},
		{Says: "refuses a key that another request already used", Rules: []string{"H10"}, Step: 4, Run: refusesAUsedKey},
		{Says: "refuses a key of less than 32 characters", Rules: []string{"H10"}, Step: 4, Run: refusesAShortKey},
		{Says: "does not keep the key of a request that was refused, or that failed",
			Rules: []string{"H10", "T2"}, Step: 4, Run: forgetsARefusal},
	}
}

// newIdempotencyKey is long enough to be impossible to guess.
func newIdempotencyKey() string {
	return randomText() + randomText() + randomText() + randomText()
}

func withKey(key, path, body string) api.Request {
	return api.Request{Method: http.MethodPost, Path: path, Body: body, Headers: map[string]string{"Idempotency-Key": key}}
}

func registersOnce(ctx context.Context, witness Witness) error {
	address, _, err := register(ctx, witness.API())
	if err != nil {
		return err
	}

	key := newIdempotencyKey()

	first := witness.API().Send(ctx, withKey(key, address+"/weighings", `{"grams":5}`))
	if err := first.Is(http.StatusOK); err != nil {
		return err
	}

	second := witness.API().Send(ctx, withKey(key, address+"/weighings", `{"grams":5}`))
	if err := second.Is(http.StatusOK); err != nil {
		return err
	}

	if second.Body != first.Body || second.Headers.Get("ETag") != first.Headers.Get("ETag") {
		return second.Wrong("expected the first answer again: %s", first.Body)
	}

	return hasGrams(ctx, witness.API(), address, 5)
}

func waitsForTheFirst(ctx context.Context, server *program.Server) error {
	client := api.Client{Address: server.Address}

	address, _, err := register(ctx, client)
	if err != nil {
		return err
	}

	key := newIdempotencyKey()
	answers := atOnce(3, func() api.Answer {
		return client.Send(ctx, withKey(key, address+"/weighings", `{"grams":5,"seconds":2}`))
	})

	for _, answer := range answers {
		if err := answer.Is(http.StatusOK); err != nil {
			return err
		}

		if answer.Body != answers[0].Body {
			return answer.Wrong("expected the same answer for the three requests: %s", answers[0].Body)
		}
	}

	return hasGrams(ctx, client, address, 5)
}

func refusesAUsedKey(ctx context.Context, witness Witness) error {
	address, _, err := register(ctx, witness.API())
	if err != nil {
		return err
	}

	key := newIdempotencyKey()
	if err := witness.API().Send(ctx, withKey(key, address+"/weighings", `{"grams":5}`)).Is(http.StatusOK); err != nil {
		return err
	}

	others := map[string]string{
		address + "/weighings": `{"grams":6}`,
		parcels:                parcelBody(field("label", "Books")),
	}
	for path, body := range others {
		answer := witness.API().Send(ctx, withKey(key, path, body))
		if err := answer.RefusesWith(http.StatusUnprocessableEntity, "idempotency_key_reused"); err != nil {
			return err
		}
	}

	return hasGrams(ctx, witness.API(), address, 5)
}

func refusesAShortKey(ctx context.Context, witness Witness) error {
	address, _, err := register(ctx, witness.API())
	if err != nil {
		return err
	}

	answer := witness.API().Send(ctx, withKey(newIdempotencyKey()[:31], address+"/weighings", `{"grams":5}`))

	problem, err := answer.Problem(http.StatusUnprocessableEntity)
	if err != nil {
		return err
	}

	isNamed := problem.Code == "idempotency_key_too_short" ||
		(len(problem.Errors) == 1 && problem.Errors[0].Code == "idempotency_key_too_short")
	if !isNamed {
		return answer.Wrong("expected idempotency_key_too_short")
	}

	return witness.API().
		Send(ctx, withKey(newIdempotencyKey()[:32], address+"/weighings", `{"grams":5}`)).
		Is(http.StatusOK)
}

func forgetsARefusal(ctx context.Context, witness Witness) error {
	address, parcel, err := register(ctx, witness.API())
	if err != nil {
		return err
	}

	return checkEach(map[string]struct {
		status     int
		path, body string
	}{
		"wrong": {http.StatusUnprocessableEntity, parcels, `{}`},
		"refused": {
			http.StatusConflict,
			parcels,
			"{" + field("trackingNumber", parcel.TrackingNumber) + `,"sender":"Ada","label":"Books"}`,
		},
		"failed": {http.StatusInternalServerError, address + "/breakages", ""},
	}, func(first struct {
		status     int
		path, body string
	},
	) error {
		key := newIdempotencyKey()
		if err := witness.API().Send(ctx, withKey(key, first.path, first.body)).Is(first.status); err != nil {
			return err
		}

		answer := witness.API().Send(ctx, withKey(key, parcels, parcelBody(field("label", "Books"))))
		if err := answer.Is(http.StatusCreated); err != nil {
			return fmt.Errorf("the same key, with a right request: %w", err)
		}

		return nil
	})
}
