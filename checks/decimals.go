package checks

import (
	"context"
	"errors"
	"net/http"

	"github.com/orbelhq/conformance/api"
)

const measurements = "/v1/measurements"

func decimals() []Check {
	return onEachDatabase(Check{
		Says:  "keeps a decimal number with 12 digits before the point and 6 after it, and refuses a longer one",
		Rules: []string{"H25"}, Step: 4,
	}, onProjectServer(keepsDecimalsExactly))
}

func keepsDecimalsExactly(ctx context.Context, client api.Client) error {
	kept := checkEach(map[string][2]string{
		"useless zeros":          {"1.250", "1.25"},
		"the smallest one":       {"-0.000001", "-0.000001"},
		"the longest one":        {"999999999999.999999", "999999999999.999999"},
		"one that a float loses": {"100000000000.000001", "100000000000.000001"},
	}, func(number [2]string) error {
		return keepsDecimal(ctx, client, number[0], number[1])
	})

	refused := checkEach(map[string]string{
		"13 digits before the point": "1000000000000",
		"7 digits after the point":   "0.0000001",
		"both":                       "-1234567890123.1234567",
	}, func(number string) error {
		return client.
			Post(ctx, measurements, objectOf(field("kilograms", number))).
			RefusesWith(http.StatusUnprocessableEntity, "invalid_decimal")
	})

	return errors.Join(kept, refused)
}

func keepsDecimal(ctx context.Context, client api.Client, given, expected string) error {
	var written, stored struct {
		ID        string `json:"id"`
		Kilograms string `json:"kilograms"`
	}

	err := client.Post(ctx, measurements, objectOf(field("kilograms", given))).Read(http.StatusCreated, &written)
	if err != nil {
		return err
	}

	answer := client.Get(ctx, measurements+"/"+written.ID)
	if err := answer.Read(http.StatusOK, &stored); err != nil {
		return err
	}

	if written != stored || stored.Kilograms != expected {
		return answer.Wrong("after %s, the measurement is %+v, expected %s", given, written, expected)
	}

	return nil
}
