package checks

import (
	"context"
	"net/http"
	"strings"

	"github.com/orbelhq/conformance/api"
)

func addresses() []Check {
	return []Check{
		{Says: "reads a field from the address, and the others from the query",
			Rules: []string{"E2", "H6"}, Step: 3, Run: readsAddressAndQuery},
		{Says: "refuses a field that comes from another place", Rules: []string{"E3"}, Step: 3, Run: refusesAnotherPlace},
		{Says: "checks a value of the address with its own type",
			Rules: []string{"E8", "H6"}, Step: 3, Run: checksTheAddress},
		{Says: "answers 404 to an address that nobody declared", Rules: []string{"H8", "H25"}, Step: 3, Run: answersNotFound},
		{Says: "answers 405 with the methods of the address",
			Rules: []string{"H13", "H8", "H25"}, Step: 3, Run: answersNotAllowed},
		{Says: "answers to HEAD as to GET", Rules: []string{"H13"}, Step: 3, Run: answersToHead},
	}
}

type countryView struct {
	CountryCode string `json:"countryCode"`
	Guests      int    `json:"guests"`
	Price       struct {
		Amount   int    `json:"amount"`
		Currency string `json:"currency"`
	} `json:"price"`
}

func readsAddressAndQuery(ctx context.Context, witness Witness) error {
	answer := witness.API().Get(ctx, countries+"FR?guests=3")

	var country countryView
	if err := answer.Read(http.StatusOK, &country); err != nil {
		return err
	}

	if country.CountryCode != "FR" || country.Guests != 3 || country.Price.Amount != 3750 ||
		country.Price.Currency != "EUR" {
		return answer.Wrong("expected FR, 3 guests and 3750 EUR")
	}

	return nil
}

func refusesAnotherPlace(ctx context.Context, witness Witness) error {
	inQuery := witness.API().Post(ctx, visits+"?guests=2", visitBody())
	if err := inQuery.Blames("guests: unknown_field"); err != nil {
		return err
	}

	addressInQuery := witness.API().Get(ctx, countries+"FR?countryCode=ML")
	if err := addressInQuery.Blames("countryCode: unknown_field"); err != nil {
		return err
	}

	inBody := witness.API().Send(ctx, api.Request{Method: http.MethodGet, Path: countries + "FR", Body: `{"guests":2}`})

	return inBody.Blames("guests: unknown_field")
}

func checksTheAddress(ctx context.Context, witness Witness) error {
	if err := witness.API().Get(ctx, countries+"france").Blames("countryCode: country_code_invalid"); err != nil {
		return err
	}

	return witness.API().Get(ctx, countries+"FR?guests=many").Blames("guests: wrong_type")
}

func answersNotFound(ctx context.Context, witness Witness) error {
	return checkEach(map[string]string{
		"unknown address":     unknownPlace,
		"root":                "/",
		"more than declared":  countries + "FR/cities",
		"version not written": "/v2/visits",
	}, func(path string) error {
		return witness.API().Get(ctx, path).RefusesWith(http.StatusNotFound, "route_not_found")
	})
}

func answersNotAllowed(ctx context.Context, witness Witness) error {
	return checkEach(map[string]api.Request{
		http.MethodGet:  {Method: http.MethodDelete, Path: countries + "FR"},
		http.MethodPost: {Method: http.MethodGet, Path: visits},
	}, func(asked api.Request) error {
		answer := witness.API().Send(ctx, asked)
		if err := answer.RefusesWith(http.StatusMethodNotAllowed, "method_not_allowed"); err != nil {
			return err
		}

		expected := http.MethodPost
		if asked.Method == http.MethodDelete {
			expected = http.MethodGet
		}

		if !strings.Contains(answer.Headers.Get("Allow"), expected) {
			return answer.Wrong("Allow is %q, expected %s in it", answer.Headers.Get("Allow"), expected)
		}

		return nil
	})
}

func answersToHead(ctx context.Context, witness Witness) error {
	answer := witness.API().Send(ctx, api.Request{Method: http.MethodHead, Path: countries + "FR"})
	if err := answer.Is(http.StatusOK); err != nil {
		return err
	}

	return answer.CheckHeader("Content-Type", "application/json")
}
