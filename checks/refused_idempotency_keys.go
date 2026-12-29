package checks

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

func refusedIdempotencyKeys() []Check {
	return []Check{
		{Says: "refuses a key that another request already used",
			Rules: []string{"H10"}, Step: 4, Run: onIdempotentAPI(refusesAUsedKey)},
		{Says: "refuses a key of less than 32 characters",
			Rules: []string{"H10"}, Step: 4, Run: onIdempotentAPI(refusesAShortKey)},
		{Says: "accepts a key of 255 characters, and no longer one",
			Rules: []string{"H10"}, Step: 4, Run: onIdempotentAPI(refusesALongKey)},
		{Says: "refuses a key when the project did not ask to keep them",
			Rules: []string{"H10", "H25", "T2"}, Step: 4, Run: refusesKeysWhenNotEnabled},
		{Says: "refuses to start when it cannot keep the keys where the project asks",
			Rules: []string{"T2", "R1"}, Step: 4, Run: refusesAWrongIdempotencyStore},
	}
}

func refusesAWrongIdempotencyStore(ctx context.Context, witness Witness) error {
	return checkEach(map[string]startRefusal{
		"an unknown store": {
			program.Settings{"IDEMPOTENCY_STORE": "memory"},
			[]string{"IDEMPOTENCY_STORE", "database", "redis"},
		},
		"redis without an address": {program.Settings{"IDEMPOTENCY_STORE": "redis"}, []string{"REDIS_URL"}},
	}, func(wrong startRefusal) error { return wrong.check(ctx, witness) })
}

func refusesKeysWhenNotEnabled(ctx context.Context, witness Witness) error {
	address, _, err := register(ctx, witness.API())
	if err != nil {
		return err
	}

	return errors.Join(
		witness.API().
			Send(ctx, withKey(newIdempotencyKey(), address+"/weighings", `{"grams":5}`)).
			RefusesWith(http.StatusBadRequest, "idempotency_not_enabled"),
		hasGrams(ctx, witness.API(), address, 0),
	)
}

func refusesAUsedKey(ctx context.Context, client api.Client) error {
	address, _, err := register(ctx, client)
	if err != nil {
		return err
	}

	key := newIdempotencyKey()
	if err := client.Send(ctx, withKey(key, address+"/weighings", `{"grams":5}`)).Is(http.StatusOK); err != nil {
		return err
	}

	others := map[string]string{
		address + "/weighings": `{"grams":6}`,
		parcels:                parcelBody(field("label", "Books")),
	}
	for path, body := range others {
		answer := client.Send(ctx, withKey(key, path, body))
		if err := answer.RefusesWith(http.StatusUnprocessableEntity, "idempotency_key_reused"); err != nil {
			return err
		}
	}

	return hasGrams(ctx, client, address, 5)
}

func refusesAShortKey(ctx context.Context, client api.Client) error {
	address, _, err := register(ctx, client)
	if err != nil {
		return err
	}

	answer := client.Send(ctx, withKey(newIdempotencyKey()[:31], address+"/weighings", `{"grams":5}`))

	problem, err := answer.Problem(http.StatusUnprocessableEntity)
	if err != nil {
		return err
	}

	isNamed := problem.Code == "idempotency_key_too_short" ||
		(len(problem.Errors) == 1 && problem.Errors[0].Code == "idempotency_key_too_short")
	if !isNamed {
		return answer.Wrong("expected idempotency_key_too_short")
	}

	return client.
		Send(ctx, withKey(newIdempotencyKey()[:32], address+"/weighings", `{"grams":5}`)).
		Is(http.StatusOK)
}

func refusesALongKey(ctx context.Context, client api.Client) error {
	const longest = 255

	key := strings.Repeat("k", longest)
	longer := client.Send(ctx, withKey(key+"k", parcels, parcelBody(field("label", "Books"))))

	if err := longer.Failure(); err != nil {
		return err
	}

	if longer.Status < http.StatusBadRequest || longer.Status >= http.StatusInternalServerError {
		return longer.Wrong("the status is %d, expected a refusal", longer.Status)
	}

	return client.Send(ctx, withKey(key, parcels, parcelBody(field("label", "Books")))).Is(http.StatusCreated)
}
