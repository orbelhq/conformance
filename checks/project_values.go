package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/program"
)

func projectValues() []Check {
	return []Check{
		{Says: "shows a value of the project as a number, or as an object when it has several fields", Rules: []string{"C27"}, Step: 4, Run: showsProjectValues},
		{Says: "refuses what a value of the project refuses, in its own words", Rules: []string{"C27", "E8"}, Step: 4, Run: refusesProjectValues},
		{Says: "keeps each field of a value in its own column", Rules: []string{"C27"}, Step: 4, Run: onDatabase(databases.PostgreSQL(postgreSQL), keepsValuesInColumns)},
		{Says: "answers 500 when the database holds a value that the project refuses, and tells it in the logs", Rules: []string{"C1", "C27", "H25"}, Step: 4, Run: onDatabase(databases.PostgreSQL(postgreSQL), failsOnAWrongRow)},
	}
}

const withValues = `"floor":-3,"insurance":{"amount":900000000000,"currency":"EUR"}`

func showsProjectValues(ctx context.Context, bench Bench) error {
	address, _, err := register(ctx, bench.API(), withValues)
	if err != nil {
		return err
	}

	parcel, err := readParcel(ctx, bench.API(), address)
	if err != nil {
		return err
	}

	if parcel.Floor == nil || *parcel.Floor != -3 {
		return fmt.Errorf("the floor is not -3: %+v", parcel)
	}

	if parcel.Insurance == nil || *parcel.Insurance != (insurance{900_000_000_000, "EUR"}) {
		return fmt.Errorf("the insurance is not the one that was sent: %+v", parcel)
	}

	return nil
}

func refusesProjectValues(ctx context.Context, bench Bench) error {
	type refused struct{ sent, fault string }

	err := each(map[string]refused{
		"too high":       {`"floor":201`, "floor: no_such_floor"},
		"too low":        {`"floor":-6`, "floor: no_such_floor"},
		"text":           {`"floor":"3"`, "floor: wrong_type"},
		"part of a unit": {`"floor":1.5`, "floor: wrong_type"},
		"null":           {`"floor":null`, "floor: wrong_type"},
	}, func(one refused) error {
		return bench.API().Post(ctx, parcels, aParcel(field("label", "Books"), one.sent)).Blames(one.fault)
	})

	several := aParcel(field("label", "Books"), `"insurance":{"amount":5,"currency":"euro"}`)

	return errors.Join(err, bench.API().Post(ctx, parcels, several).Refuses(http.StatusUnprocessableEntity))
}

func keepsValuesInColumns(ctx context.Context, bench Bench, database *databases.Database) error {
	return onServer(program.Settings{"DATABASE_URL": database.Address()}, func(ctx context.Context, server *program.Server) error {
		client := api.Client{Address: server.Address}

		if _, _, err := register(ctx, client, withValues); err != nil {
			return err
		}

		stored, err := database.Run(ctx, "SELECT insurance_amount, insurance_currency, floor FROM parcels;")
		if err != nil {
			return err
		}

		if stored != "900000000000|EUR|-3" {
			return fmt.Errorf("the columns hold %q", stored)
		}

		return nil
	})(ctx, bench)
}

// failsOnAWrongRow blames the service and not the caller, who sent nothing wrong.
func failsOnAWrongRow(ctx context.Context, bench Bench, database *databases.Database) error {
	return onServer(program.Settings{"DATABASE_URL": database.Address()}, func(ctx context.Context, server *program.Server) error {
		client := api.Client{Address: server.Address}

		address, _, err := register(ctx, client, withValues)
		if err != nil {
			return err
		}

		return each(map[string]string{
			"a floor that does not exist": "UPDATE parcels SET floor = 500, insurance_currency = 'EUR';",
			"a wrong currency":            "UPDATE parcels SET floor = 1, insurance_currency = 'eur';",
		}, func(change string) error {
			if _, err := database.Run(ctx, change); err != nil {
				return err
			}

			answer := client.Post(ctx, address+"/weighings", `{"grams":1}`)
			if err := answer.RefusesWith(http.StatusInternalServerError, "internal"); err != nil {
				return err
			}

			lines, err := server.Output.Of(ctx, answer.RequestID)
			if err != nil {
				return err
			}

			_, err = failureIn(lines)

			return err
		})
	})(ctx, bench)
}
