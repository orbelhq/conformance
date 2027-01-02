package checks

import (
	"context"
	"fmt"
	"net/http"
	"strings"
)

func inputs() []Check {
	return []Check{
		{Says: "names every wrong field in one answer", Rules: []string{"E8", "H8"}, Step: 3, Run: namesEveryFault},
		{Says: "gives the limits of a field with its fault", Rules: []string{"E8"}, Step: 3, Run: givesTheLimits},
		{Says: "accepts both ends of a limit and refuses what is after", Rules: []string{"E8"}, Step: 3, Run: holdsBothEnds},
		{Says: "refuses a value of another type, and never converts it",
			Rules: []string{"E8"}, Step: 3, Run: refusesAnotherType},
		{Says: "asks for a field that has no usual value, and fills the others",
			Rules: []string{"E7", "H6"}, Step: 3, Run: asksForWhatIsRequired},
		{Says: "refuses null for a field that can be left out",
			Rules: []string{"E7", "H13", "H25"}, Step: 3, Run: refusesNull},
		{Says: "says wrong_type for a number in the place of a text to choose, and unknown_choice for another text",
			Rules: []string{"H25"}, Step: 8, Run: onScheduleWitness(saysWhyAChoiceIsWrong)},
		{Says: "refuses an unknown field, at any place", Rules: []string{"H9"}, Step: 3, Run: refusesAnUnknownField},
	}
}

func namesEveryFault(ctx context.Context, witness Witness) error {
	body := `{"phones":["+33612345678","06"],"email":"ada","note":"","guests":0,"color":"red"}`

	return witness.API().Post(ctx, visits, body).Blames(
		"startsAt: required",
		"phones.1: phone_number_invalid",
		"email: invalid_email",
		"note: wrong_length",
		"guests: out_of_range",
		"color: unknown_field",
	)
}

func givesTheLimits(ctx context.Context, witness Witness) error {
	expected := map[string][2]int{`"guests":51`: {1, 50}, field("note", strings.Repeat("a", 21)): {1, 20}}

	for sent, limits := range expected {
		answer := witness.API().Post(ctx, visits, visitBody(sent))

		problem, err := answer.Problem(http.StatusUnprocessableEntity)
		if err != nil {
			return err
		}

		if len(problem.Errors) != 1 {
			return answer.Wrong("%d faults, expected 1", len(problem.Errors))
		}

		fault := problem.Errors[0]
		if fault.Min == nil || fault.Max == nil || *fault.Min != limits[0] || *fault.Max != limits[1] {
			return answer.Wrong("the fault does not say min %d and max %d", limits[0], limits[1])
		}
	}

	return nil
}

func holdsBothEnds(ctx context.Context, witness Witness) error {
	accepted := checkEach(map[string]string{
		"1 guest":          `"guests":1`,
		"50 guests":        `"guests":50`,
		"1 character":      field("note", "é"),
		"20 characters":    field("note", strings.Repeat("é", 20)),
		"no limit reached": `"guests":25`,
	}, func(sent string) error {
		return witness.API().Post(ctx, visits, visitBody(sent)).Is(http.StatusCreated)
	})
	if accepted != nil {
		return accepted
	}

	if err := witness.API().Post(ctx, visits, visitBody(`"guests":51`)).Blames("guests: out_of_range"); err != nil {
		return err
	}

	return witness.API().Post(ctx, visits, visitBody(field("note", strings.Repeat("é", 21)))).Blames("note: wrong_length")
}

func refusesAnotherType(ctx context.Context, witness Witness) error {
	return checkEach(map[string]string{
		"text for a number":          `"guests":"2"`,
		"number with a comma":        `"guests":2.5`,
		"yes or no for a number":     `"guests":true`,
		"list for a number":          `"guests":[2]`,
		"object for a number":        `"guests":{}`,
		"number that no type holds":  `"guests":99999999999999999999999999`,
		"number that is not finite":  `"guests":1e999`,
		"number for a text":          `"note":2`,
		"text for a list, elsewhere": `"note":["a"]`,
	}, func(sent string) error {
		name, _, _ := strings.Cut(strings.TrimPrefix(sent, `"`), `"`)

		return witness.API().Post(ctx, visits, visitBody(sent)).Blames(name + ": wrong_type")
	})
}

func asksForWhatIsRequired(ctx context.Context, witness Witness) error {
	if err := witness.API().Post(ctx, visits, `{}`).Blames("startsAt: required", "phones: required"); err != nil {
		return err
	}

	answer := witness.API().Post(ctx, visits, visitBody())

	var visit visitView
	if err := answer.Read(http.StatusCreated, &visit); err != nil {
		return err
	}

	if visit.Guests != 1 {
		return answer.Wrong("guests is %d, expected its usual value, 1", visit.Guests)
	}

	return nil
}

func refusesNull(ctx context.Context, witness Witness) error {
	for _, name := range []string{"email", "note", "guests"} {
		if err := witness.API().Post(ctx, visits, visitBody(`"`+name+`":null`)).Blames(name + ": wrong_type"); err != nil {
			return err
		}
	}

	return nil
}

// saysWhyAChoiceIsWrong sends the state of a meter, which is one of three texts.
func saysWhyAChoiceIsWrong(ctx context.Context, server scheduleServer) error {
	for sent, code := range map[string]string{
		"5": "wrong_type", "true": "wrong_type", "null": "wrong_type", `"5"`: "unknown_choice", `"lost"`: "unknown_choice",
	} {
		if err := server.client.Post(ctx, meterStates, `{"state":`+sent+`}`).Blames("state: " + code); err != nil {
			return fmt.Errorf("%s: %w", sent, err)
		}
	}

	return nil
}

func refusesAnUnknownField(ctx context.Context, witness Witness) error {
	for name, value := range map[string]string{"isAdmin": "true", "starts_at": `"2027-01-05T10:00:00Z"`} {
		body := visitBody(quoted(name) + ":" + value)
		if err := witness.API().Post(ctx, visits, body).Blames(name + ": unknown_field"); err != nil {
			return err
		}
	}

	return witness.API().Get(ctx, countries+"FR?guests=2&debug=1").Blames("debug: unknown_field")
}
