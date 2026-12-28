package checks

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"reflect"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

func storage() []Check {
	return []Check{
		{Says: "reads a thing again as it was stored, with its lists and its values of several fields", Rules: []string{"D6", "C27", "H4"}, Step: 4, Run: readsWhatItStored},
		{Says: "refuses to store a value that its own class refuses", Rules: []string{"C27"}, Step: 4, Run: refusesAWrongInsurance},
		{Says: "answers 404 to a thing that does not exist", Rules: []string{"D6"}, Step: 4, Run: findsNothing},
		{Says: "keeps its tables and what they hold when it starts again", Rules: []string{"L4", "D6"}, Step: 4, Run: startsAgain},
		{Says: "prepares its tables once when two servers start together", Rules: []string{"L4"}, Step: 4, Run: startsTwice},
	}
}

func readsWhatItStored(ctx context.Context, bench Bench) error {
	return each(map[string]string{
		"every field":    `"priority":7,"insurance":{"amount":900000000000,"currency":"EUR"},"lines":[{"item":"Zoé 😀","quantity":2},{"item":"a","quantity":1}]`,
		"no insurance":   `"lines":[{"item":"b","quantity":3}]`,
		"nothing inside": `"priority":0`,
	}, func(sent string) error {
		address, stored, err := register(ctx, bench.API(), sent)
		if err != nil {
			return err
		}

		answer := bench.API().Get(ctx, address)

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

func refusesAWrongInsurance(ctx context.Context, bench Bench) error {
	answer := bench.API().Post(ctx, parcels, aParcel(field("label", "Books"), `"insurance":{"amount":5,"currency":"euro"}`))

	return answer.Refuses(http.StatusUnprocessableEntity)
}

func findsNothing(ctx context.Context, bench Bench) error {
	return bench.API().Get(ctx, parcels+"/01a2bebf-bad9-7eff-9eb7-f547342e8c61").Refuses(http.StatusNotFound)
}

// ownDatabase is a new SQLite file, or the shared database.
func ownDatabase(bench Bench) program.Settings {
	if bench.Program.Database != "" {
		return nil
	}

	return program.Settings{"DATABASE_URL": "sqlite:" + filepath.Join(bench.Server.Folder(), newNumber()+".db")}
}

func startsAgain(ctx context.Context, bench Bench) error {
	settings := ownDatabase(bench)

	var address string

	first := onServer(settings, func(ctx context.Context, server *program.Server) error {
		found, _, err := register(ctx, api.Client{Address: server.Address})
		address = found

		return err
	})
	if err := first(ctx, bench); err != nil {
		return err
	}

	return onServer(settings, func(ctx context.Context, server *program.Server) error {
		return api.Client{Address: server.Address}.Get(ctx, address).Is(http.StatusOK)
	})(ctx, bench)
}

func startsTwice(ctx context.Context, bench Bench) error {
	settings := ownDatabase(bench)
	ends := make(chan error, 2)

	for range cap(ends) {
		go func() {
			ends <- onServer(settings, func(ctx context.Context, server *program.Server) error {
				_, _, err := register(ctx, api.Client{Address: server.Address})

				return err
			})(ctx, bench)
		}()
	}

	return errors.Join(<-ends, <-ends)
}
