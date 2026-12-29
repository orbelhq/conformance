package checks

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
)

type visitView struct {
	ID       string   `json:"id"`
	StartsAt string   `json:"startsAt"`
	Phones   []string `json:"phones"`
	Email    string   `json:"email"`
	Note     string   `json:"note"`
	Guests   int      `json:"guests"`
}

func values() []Check {
	return []Check{
		{Says: "gives a UUID version 7 to a new thing", Rules: []string{"H6"}, Step: 3, Run: givesAnOrderedID},
		{Says: "shows an instant in UTC, whatever the offset it received", Rules: []string{"H6"}, Step: 3, Run: showsUTC},
		{Says: "refuses an instant that is not one", Rules: []string{"H6", "E8"}, Step: 3, Run: refusesAWrongInstant},
	}
}

func givesAnOrderedID(ctx context.Context, witness Witness) error {
	answer := witness.API().Post(ctx, visits, visitBody())

	var visit visitView
	if err := answer.Read(http.StatusCreated, &visit); err != nil {
		return err
	}

	return isUUIDVersion7(visit.ID)
}

func isUUIDVersion7(id string) error {
	if !regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`).MatchString(id) {
		return fmt.Errorf("the identifier is %q, expected a UUID version 7", id)
	}

	return nil
}

func showsUTC(ctx context.Context, witness Witness) error {
	return checkEach(map[string]string{
		"UTC":            "2027-01-05T08:00:00Z",
		"two hours more": "2027-01-05T10:00:00+02:00",
		"another day":    "2027-01-04T20:30:00-11:30",
		"milliseconds":   "2027-01-05T08:00:00.000Z",
	}, func(sent string) error {
		answer := witness.API().Post(ctx, visits, `{"startsAt":"`+sent+`","phones":["+33612345678"]}`)

		var visit visitView
		if err := answer.Read(http.StatusCreated, &visit); err != nil {
			return err
		}

		if !regexp.MustCompile(`^2027-01-05T08:00:00(\.0+)?Z$`).MatchString(visit.StartsAt) {
			return answer.Wrong("startsAt is %q, expected 2027-01-05T08:00:00Z", visit.StartsAt)
		}

		return nil
	})
}

func refusesAWrongInstant(ctx context.Context, witness Witness) error {
	return checkEach(map[string]string{
		"no offset":            "2027-01-05T08:00:00",
		"day that is missing":  "2027-02-30T08:00:00Z",
		"hour that is missing": "2027-01-05T25:00:00Z",
		"words":                "tomorrow",
		"empty":                "",
	}, func(sent string) error {
		body := `{"startsAt":"` + sent + `","phones":["+33612345678"]}`

		return witness.API().Post(ctx, visits, body).Blames("startsAt: invalid_date")
	})
}
