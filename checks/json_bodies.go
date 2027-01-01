package checks

import (
	"context"
	"net/http"
	"strings"
)

func jsonBodies() []Check {
	return []Check{
		{Says: "refuses a body that two programs could read differently",
			Rules: []string{"H6", "H25"}, Step: 3, Run: refusesUnclearJSON},
		{Says: "accepts 64 levels of JSON and refuses 65", Rules: []string{"H6", "H17"}, Step: 3, Run: limitsTheDepth},
		{Says: "refuses a JSON of 40,000 levels, and stays up", Rules: []string{"H6"}, Step: 3, Run: survivesADeepBody},
		{Says: "refuses a name written in another case", Rules: []string{"H6", "H9"}, Step: 3, Run: refusesAnotherCase},
		{Says: "reads the escaped characters of a text", Rules: []string{"H6"}, Step: 3, Run: readsEscapedText},
	}
}

func refusesUnclearJSON(ctx context.Context, witness Witness) error {
	return checkEach(map[string]string{
		"key written twice":           visitBody(`"guests":1`, `"guests":2`),
		"key written twice, escaped":  visitBody(`"guests":1`, `"\u0067uests":2`),
		"text after the JSON":         visitBody() + "{}",
		"letter after the JSON":       visitBody() + "x",
		"cut JSON":                    strings.TrimSuffix(visitBody(), "}"),
		"comma after the last field":  strings.TrimSuffix(visitBody(), "}") + ",}",
		"comment":                     "/* visit */" + visitBody(),
		"simple quotes":               strings.ReplaceAll(visitBody(), `"`, "'"),
		"number that JSON lacks":      visitBody(`"guests":NaN`),
		"number that starts with 0":   visitBody(`"guests":01`),
		"text that is not UTF-8":      visitBody("\"note\":\"\xff\""),
		"UTF-8 written too long":      visitBody("\"note\":\"\xc0\xaf\""),
		"line break inside of a text": visitBody("\"note\":\"a\nb\""),
	}, func(body string) error {
		return witness.API().Post(ctx, visits, body).RefusesWith(http.StatusBadRequest, "invalid_json")
	})
}

func limitsTheDepth(ctx context.Context, witness Witness) error {
	// The object is the first level.
	if err := witness.API().Post(ctx, visits, visitBody(`"note":`+nested(63))).Blames("note: wrong_type"); err != nil {
		return err
	}

	return witness.API().
		Post(ctx, visits, visitBody(`"note":`+nested(64))).
		RefusesWith(http.StatusBadRequest, "invalid_json")
}

// survivesADeepBody stays under the largest number of values, which has another refusal.
func survivesADeepBody(ctx context.Context, witness Witness) error {
	answer := witness.API().Post(ctx, visits, visitBody(`"note":`+nested(40_000)))
	if err := answer.RefusesWith(http.StatusBadRequest, "invalid_json"); err != nil {
		return err
	}

	return witness.API().Post(ctx, visits, visitBody()).Is(http.StatusCreated)
}

func refusesAnotherCase(ctx context.Context, witness Witness) error {
	return witness.API().Post(ctx, visits, visitBody(`"Guests":2`)).Blames("Guests: unknown_field")
}

func readsEscapedText(ctx context.Context, witness Witness) error {
	answer := witness.API().Post(ctx, visits, visitBody(`"note":"caf\u00e9 \ud83d\ude00 \"\\"`))

	var visit visitView
	if err := answer.Read(http.StatusCreated, &visit); err != nil {
		return err
	}

	if expected := `café 😀 "\`; visit.Note != expected {
		return answer.Wrong("note is %q, expected %q", visit.Note, expected)
	}

	return nil
}

func nested(levels int) string {
	return strings.Repeat("[", levels) + strings.Repeat("]", levels)
}
