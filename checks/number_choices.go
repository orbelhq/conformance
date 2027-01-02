package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/orbelhq/conformance/api"
)

// visitLengths is the address whose field `minutes` is one of the numbers 30, 60 and 90.
const visitLengths = "/v1/visit-lengths"

func numberChoices() []Check {
	return []Check{
		{Says: "takes a number among those to choose, in the body and in the address",
			Rules: []string{"E8"}, Step: 3, Run: takesANumberToChoose},
		{Says: "says wrong_type for a text in the place of a number to choose, and unknown_choice for another number",
			Rules: []string{"H25"}, Step: 3, Run: saysWhyANumberIsNoChoice},
		{Says: "gives the numbers to choose with the refusal of another one",
			Rules: []string{"E8"}, Step: 3, Run: givesTheNumbersToChoose},
	}
}

func takesANumberToChoose(ctx context.Context, witness Witness) error {
	return errors.Join(
		givesMinutes(postMinutes(ctx, witness, "60"), 60),
		givesMinutes(witness.API().Get(ctx, visitLengths+"?minutes=90"), 90),
	)
}

func saysWhyANumberIsNoChoice(ctx context.Context, witness Witness) error {
	var failures []error

	for sent, code := range map[string]string{
		`"30"`: "wrong_type", `"long"`: "wrong_type", "true": "wrong_type", "null": "wrong_type",
		"45": "unknown_choice", "0": "unknown_choice", "-30": "unknown_choice",
	} {
		failures = append(failures, blamesMinutes(postMinutes(ctx, witness, sent), sent, code))
	}

	for sent, code := range map[string]string{"long": "wrong_type", "45": "unknown_choice"} {
		answer := witness.API().Get(ctx, visitLengths+"?minutes="+sent)
		failures = append(failures, blamesMinutes(answer, "the address with "+sent, code))
	}

	return errors.Join(failures...)
}

func blamesMinutes(answer api.Answer, sent, code string) error {
	if err := answer.Blames("minutes: " + code); err != nil {
		return fmt.Errorf("%s: %w", sent, err)
	}

	return nil
}

func givesTheNumbersToChoose(ctx context.Context, witness Witness) error {
	answer := postMinutes(ctx, witness, "45")

	problem, err := answer.Problem(http.StatusUnprocessableEntity)
	if err != nil {
		return err
	}

	// A number of JSON is a float64 in Go.
	if len(problem.Errors) != 1 || !slices.Equal(problem.Errors[0].Choices, []any{30.0, 60.0, 90.0}) {
		return answer.Wrong("the refusal does not give the choices 30, 60 and 90")
	}

	return nil
}

func postMinutes(ctx context.Context, witness Witness, sent string) api.Answer {
	return witness.API().Post(ctx, visitLengths, fmt.Sprintf(`{"minutes":%s}`, sent))
}

func givesMinutes(answer api.Answer, minutes int) error {
	var length struct {
		Minutes int `json:"minutes"`
	}

	err := answer.Read(http.StatusOK, &length)
	if err == nil && length.Minutes != minutes {
		err = answer.Wrong("minutes is %d, expected %d", length.Minutes, minutes)
	}

	return err
}
