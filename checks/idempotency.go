package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/program"
)

// keysInDatabase is what `orbel add idempotency` writes in the settings of a project.
func keysInDatabase() program.Settings {
	return program.Settings{"IDEMPOTENCY_STORE": "database"}
}

func idempotency() []Check {
	return []Check{
		{Says: "does once a request that comes twice with the same key",
			Rules: []string{"H10", "T2"}, Step: 4, Run: onIdempotentAPI(weighsOnce)},
		{Says: "makes the second request wait for the answer of the first",
			Rules: []string{"H10"}, Step: 4, Run: onIdempotentAPI(waitsForTheFirst)},
		{Says: "keeps apart the same key of two users",
			Rules: []string{"H10"}, Step: 6, Run: onAccountServer(keysInDatabase(), separatesTheKeysOfUsers)},
		{Says: "keeps neither the key nor the answer in a form that the database can show",
			Rules: []string{"H10"}, Step: 4, Run: onDatabase(databases.PostgreSQL(postgreSQL), hidesTheKeyAndTheAnswer)},
		{Says: "does not keep the key of a request that was refused, or that failed",
			Rules: []string{"H10", "T2"}, Step: 4, Run: onIdempotentAPI(forgetsARefusal)},
	}
}

func onIdempotentAPI(run func(context.Context, api.Client) error) func(context.Context, Witness) error {
	return onServer(keysInDatabase(), func(ctx context.Context, server *program.Server) error {
		return run(ctx, api.Client{Address: server.Address})
	})
}

// newIdempotencyKey is long enough to be impossible to guess.
func newIdempotencyKey() string {
	return randomText() + randomText() + randomText() + randomText()
}

func withKey(key, path, body string) api.Request {
	return api.Request{Method: http.MethodPost, Path: path, Body: body, Headers: map[string]string{"Idempotency-Key": key}}
}

func weighsOnce(ctx context.Context, client api.Client) error {
	address, _, err := register(ctx, client)
	if err != nil {
		return err
	}

	key := newIdempotencyKey()

	first := client.Send(ctx, withKey(key, address+"/weighings", `{"grams":5}`))
	if err := first.Is(http.StatusOK); err != nil {
		return err
	}

	second := client.Send(ctx, withKey(key, address+"/weighings", `{"grams":5}`))
	if err := second.Is(http.StatusOK); err != nil {
		return err
	}

	return errors.Join(repeats(second, first), hasGrams(ctx, client, address, 5))
}

// repeats expects the answer that the first request of this key received.
func repeats(second, first api.Answer) error {
	if second.Body != first.Body || second.Headers.Get("ETag") != first.Headers.Get("ETag") {
		return second.Wrong("expected the first answer again: %s", first.Body)
	}

	return nil
}

func waitsForTheFirst(ctx context.Context, client api.Client) error {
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

func separatesTheKeysOfUsers(ctx context.Context, server accountServer) error {
	member, memberErr := server.createSignedInUser(ctx, memberEmail, program.CreateMember)
	teammate, teammateErr := server.createSignedInUser(ctx, teammateEmail, program.CreateTeammate)

	if err := errors.Join(memberErr, teammateErr); err != nil {
		return err
	}

	request := withKey(newIdempotencyKey(), notes, "{"+field("text", "hello")+"}")

	request.Headers["Authorization"] = "Bearer " + member.token
	first := server.client.Send(ctx, request)

	request.Headers["Authorization"] = "Bearer " + teammate.token
	second := server.client.Send(ctx, request)

	if err := errors.Join(first.Is(http.StatusCreated), second.Is(http.StatusCreated)); err != nil {
		return err
	}

	if first.Body == second.Body {
		return second.Wrong("a user received the answer that another one had")
	}

	return nil
}

func hidesTheKeyAndTheAnswer(ctx context.Context, witness Witness, database *databases.Database) error {
	settings := keysInDatabase()
	settings["DATABASE_URL"] = database.Address()

	return onServer(settings, func(ctx context.Context, server *program.Server) error {
		const label = "A very private label"

		key := newIdempotencyKey()
		client := api.Client{Address: server.Address}

		answer := client.Send(ctx, withKey(key, parcels, parcelBody(field("label", label))))
		if err := answer.Is(http.StatusCreated); err != nil {
			return err
		}

		kept, err := database.Run(ctx, "SELECT row_to_json(idempotency_keys) FROM idempotency_keys;")
		if err != nil {
			return err
		}

		if kept == "" || strings.Contains(kept, key) || strings.Contains(kept, label) {
			return fmt.Errorf("expected one row, without the key %s and without the answer: %.800s", key, kept)
		}

		return nil
	})(ctx, witness)
}

func forgetsARefusal(ctx context.Context, client api.Client) error {
	address, parcel, err := register(ctx, client)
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
		if err := client.Send(ctx, withKey(key, first.path, first.body)).Is(first.status); err != nil {
			return err
		}

		answer := client.Send(ctx, withKey(key, parcels, parcelBody(field("label", "Books"))))
		if err := answer.Is(http.StatusCreated); err != nil {
			return fmt.Errorf("the same key, with a right request: %w", err)
		}

		return nil
	})
}
