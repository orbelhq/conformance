package checks

import (
	"context"
	"errors"
	"net/http"
	"reflect"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

func storage() []Check {
	return []Check{
		{Says: "reads a thing again as it was stored, with its lists and its values of several fields",
			Rules: []string{"D6", "C27", "H4"}, Step: 4, Run: readsWhatItStored},
		{Says: "answers 404 to a thing that does not exist", Rules: []string{"D6"}, Step: 4, Run: findsNothing},
		{Says: "keeps its tables and what they hold when it migrates and starts again",
			Rules: []string{"L4", "D6"}, Step: 4, Run: startsAgain},
		{Says: "creates its tables once when two servers migrate and start together",
			Rules: []string{"L4"}, Step: 4, Run: startsTwoServersTogether},
	}
}

func readsWhatItStored(ctx context.Context, witness Witness) error {
	return checkEach(map[string]string{
		"every field": `"priority":7,"floor":-3,"insurance":{"amount":900000000000,"currency":"EUR"},` +
			`"lines":[{"item":"Zoé 😀","quantity":2},{"item":"a","quantity":1}]`,
		"no insurance":   `"lines":[{"item":"b","quantity":3}]`,
		"nothing inside": `"priority":0`,
	}, func(sent string) error {
		address, stored, err := register(ctx, witness.API(), sent)
		if err != nil {
			return err
		}

		answer := witness.API().Get(ctx, address)

		var read parcelView
		if err := answer.Read(http.StatusOK, &read); err != nil {
			return err
		}

		if !reflect.DeepEqual(read, stored) {
			return answer.Wrong("expected what the creation answered: %+v", stored)
		}

		return nil
	})
}

func findsNothing(ctx context.Context, witness Witness) error {
	return witness.API().
		Get(ctx, parcels+"/01a2bebf-bad9-7eff-9eb7-f547342e8c61").
		RefusesWith(http.StatusNotFound, "parcel_not_found")
}

// ownDatabase is a new SQLite file, or the shared database.
func ownDatabase(witness Witness) (program.Settings, error) {
	if witness.Program.Database != "" {
		return program.Settings{}, nil
	}

	address, err := program.EmptySQLite(witness.Server.Folder(), randomText()+".db")

	return program.Settings{"DATABASE_URL": address}, err
}

func startsAgain(ctx context.Context, witness Witness) error {
	settings, err := ownDatabase(witness)
	if err != nil {
		return err
	}

	var address string

	first := onServer(settings, func(ctx context.Context, server *program.Server) error {
		found, _, err := register(ctx, api.Client{Address: server.Address})
		address = found

		return err
	})
	if err := first(ctx, witness); err != nil {
		return err
	}

	return onServer(settings, func(ctx context.Context, server *program.Server) error {
		return api.Client{Address: server.Address}.Get(ctx, address).Is(http.StatusOK)
	})(ctx, witness)
}

func startsTwoServersTogether(ctx context.Context, witness Witness) error {
	settings, err := ownDatabase(witness)
	if err != nil {
		return err
	}
	ends := make(chan error, 2)

	for range cap(ends) {
		go func() {
			ends <- onServer(settings, func(ctx context.Context, server *program.Server) error {
				_, _, err := register(ctx, api.Client{Address: server.Address})

				return err
			})(ctx, witness)
		}()
	}

	return errors.Join(<-ends, <-ends)
}
