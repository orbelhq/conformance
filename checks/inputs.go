package checks

import (
	"context"
	"net/http"
	"strings"
)

func inputs() []Check {
	return []Check{
		{Says: "names every wrong field in one answer", Rules: []string{"E8", "H8"}, Step: 3, Run: namesEveryFault},
		{Says: "gives the limits of a field with its fault", Rules: []string{"E8"}, Step: 3, Run: givesTheLimits},
		{Says: "accepts both ends of a limit and refuses what is after", Rules: []string{"E8"}, Step: 3, Run: holdsBothEnds},
		{Says: "refuses a value of another type, and never converts it", Rules: []string{"E8"}, Step: 3, Run: refusesAnotherType},
		{Says: "asks for a field that has no usual value, and fills the others", Rules: []string{"E7", "H6"}, Step: 3, Run: asksForWhatIsRequired},
		{Says: "refuses null for a field that can be left out", Rules: []string{"E7", "H13"}, Step: 3, Run: refusesNull},
		{Says: "refuses an unknown field, at any place", Rules: []string{"H9"}, Step: 3, Run: refusesAnUnknownField},
	}
}

func namesEveryFault(ctx context.Context, bench Bench) error {
	body := `{"phones":["+33612345678","06"],"email":"ada","note":"","guests":0,"color":"red"}`

	return bench.API().Post(ctx, visits, body).Blames(
		"startsAt: required",
		"phones.1: phone_number_invalid",
		"email: invalid_email",
		"note: wrong_length",
		"guests: out_of_range",
		"color: unknown_field",
	)
}

func givesTheLimits(ctx context.Context, bench Bench) error {
	expected := map[string][2]int{`"guests":51`: {1, 50}, field("note", strings.Repeat("a", 21)): {1, 20}}

	for sent, limits := range expected {
		answer := bench.API().Post(ctx, visits, aVisit(sent))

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

func holdsBothEnds(ctx context.Context, bench Bench) error {
	accepted := each(map[string]string{
		"1 guest":          `"guests":1`,
		"50 guests":        `"guests":50`,
		"1 character":      field("note", "é"),
		"20 characters":    field("note", strings.Repeat("é", 20)),
		"no limit reached": `"guests":25`,
	}, func(sent string) error {
		return bench.API().Post(ctx, visits, aVisit(sent)).Is(http.StatusCreated)
	})
	if accepted != nil {
		return accepted
	}

	if err := bench.API().Post(ctx, visits, aVisit(`"guests":51`)).Blames("guests: out_of_range"); err != nil {
		return err
	}

	return bench.API().Post(ctx, visits, aVisit(field("note", strings.Repeat("é", 21)))).Blames("note: wrong_length")
}

func refusesAnotherType(ctx context.Context, bench Bench) error {
	return each(map[string]string{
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

		return bench.API().Post(ctx, visits, aVisit(sent)).Blames(name + ": wrong_type")
	})
}

func asksForWhatIsRequired(ctx context.Context, bench Bench) error {
	if err := bench.API().Post(ctx, visits, `{}`).Blames("startsAt: required", "phones: required"); err != nil {
		return err
	}

	answer := bench.API().Post(ctx, visits, aVisit())

	var visit visitView
	if err := answer.Read(http.StatusCreated, &visit); err != nil {
		return err
	}

	if visit.Guests != 1 {
		return answer.Wrong("guests is %d, expected its usual value, 1", visit.Guests)
	}

	return nil
}

func refusesNull(ctx context.Context, bench Bench) error {
	for _, name := range []string{"email", "note", "guests"} {
		answer := bench.API().Post(ctx, visits, aVisit(`"`+name+`":null`))

		problem, err := answer.Problem(http.StatusUnprocessableEntity)
		if err != nil {
			return err
		}

		if len(problem.Errors) != 1 || problem.Errors[0].Field != name {
			return answer.Wrong("the fault does not name %s", name)
		}
	}

	return nil
}

func refusesAnUnknownField(ctx context.Context, bench Bench) error {
	if err := bench.API().Post(ctx, visits, aVisit(`"isAdmin":true`)).Blames("isAdmin: unknown_field"); err != nil {
		return err
	}

	return bench.API().Get(ctx, countries+"FR?guests=2&debug=1").Blames("debug: unknown_field")
}
