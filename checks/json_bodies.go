package checks

import (
	"context"
	"net/http"
	"strings"
)

func jsonBodies() []Check {
	return []Check{
		{Says: "refuses a body that two programs could read differently", Rules: []string{"H6", "H25"}, Step: 3, Run: refusesUnclearJSON},
		{Says: "accepts 64 levels of JSON and refuses 65", Rules: []string{"H6", "H17"}, Step: 3, Run: limitsTheDepth},
		{Says: "answers to a JSON of 100,000 levels, and stays up", Rules: []string{"H6"}, Step: 3, Run: survivesADeepBody},
		{Says: "refuses a name written in another case", Rules: []string{"H6", "H9"}, Step: 3, Run: refusesAnotherCase},
		{Says: "reads the escaped characters of a text", Rules: []string{"H6"}, Step: 3, Run: readsEscapedText},
	}
}

func refusesUnclearJSON(ctx context.Context, bench Bench) error {
	return each(map[string]string{
		"key written twice":           aVisit(`"guests":1`, `"guests":2`),
		"key written twice, escaped":  aVisit(`"guests":1`, `"\u0067uests":2`),
		"text after the JSON":         aVisit() + "{}",
		"letter after the JSON":       aVisit() + "x",
		"cut JSON":                    strings.TrimSuffix(aVisit(), "}"),
		"comma after the last field":  strings.TrimSuffix(aVisit(), "}") + ",}",
		"comment":                     "/* visit */" + aVisit(),
		"simple quotes":               strings.ReplaceAll(aVisit(), `"`, "'"),
		"number that JSON lacks":      aVisit(`"guests":NaN`),
		"number that starts with 0":   aVisit(`"guests":01`),
		"text that is not UTF-8":      aVisit("\"note\":\"\xff\""),
		"UTF-8 written too long":      aVisit("\"note\":\"\xc0\xaf\""),
		"line break inside of a text": aVisit("\"note\":\"a\nb\""),
	}, func(body string) error {
		return bench.API().Post(ctx, visits, body).RefusesWith(http.StatusBadRequest, "invalid_json")
	})
}

func limitsTheDepth(ctx context.Context, bench Bench) error {
	// The object is the first level.
	if err := bench.API().Post(ctx, visits, aVisit(`"note":`+nested(63))).Blames("note: wrong_type"); err != nil {
		return err
	}

	return bench.API().Post(ctx, visits, aVisit(`"note":`+nested(64))).RefusesWith(http.StatusBadRequest, "invalid_json")
}

func survivesADeepBody(ctx context.Context, bench Bench) error {
	if err := bench.API().Post(ctx, visits, aVisit(`"note":`+nested(100_000))).RefusesWith(http.StatusBadRequest, "invalid_json"); err != nil {
		return err
	}

	return bench.API().Post(ctx, visits, aVisit()).Is(http.StatusCreated)
}

func refusesAnotherCase(ctx context.Context, bench Bench) error {
	return bench.API().Post(ctx, visits, aVisit(`"Guests":2`)).Blames("Guests: unknown_field")
}

func readsEscapedText(ctx context.Context, bench Bench) error {
	answer := bench.API().Post(ctx, visits, aVisit(`"note":"caf\u00e9 \ud83d\ude00 \"\\"`))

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
