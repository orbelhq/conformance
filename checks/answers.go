package checks

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	"github.com/orbelhq/conformance/api"
)

func answers() []Check {
	return []Check{
		{Says: "gives the address of what it created", Rules: []string{"E11", "H13", "X12"}, Step: 3, Run: givesTheLocation},
		{Says: "answers to a refusal of the business with its own code",
			Rules: []string{"H8"}, Step: 3, Run: answersWithTheRefusal},
		{Says: "answers 500 to a failure, without its cause",
			Rules: []string{"H8", "X12", "H25"}, Step: 3, Run: hidesTheCause},
		{Says: "stays up after a view that JSON cannot write", Rules: []string{"H8"}, Step: 3, Run: survivesAnUnwritableView},
		{Says: "refuses a body that is not announced as JSON",
			Rules: []string{"H13", "H8", "H25"}, Step: 3, Run: refusesAnotherFormat},
		{Says: "refuses to answer in a format that it does not have",
			Rules: []string{"H13", "H8", "H25"}, Step: 3, Run: refusesToAnswerInAnotherFormat},
		{Says: "sends the protective headers on every answer", Rules: []string{"H13"}, Step: 3, Run: sendsProtectiveHeaders},
	}
}

func givesTheLocation(ctx context.Context, witness Witness) error {
	answer := witness.API().Post(ctx, visits, visitBody())

	var visit visitView
	if err := answer.Read(http.StatusCreated, &visit); err != nil {
		return err
	}

	location, err := url.Parse(answer.Headers.Get("Location"))
	if err != nil || location.Path != visits+"/"+visit.ID {
		return answer.Wrong("Location is %q, expected %s/%s", answer.Headers.Get("Location"), visits, visit.ID)
	}

	return nil
}

func answersWithTheRefusal(ctx context.Context, witness Witness) error {
	closed := witness.API().Get(ctx, countries+"XX")
	if err := closed.RefusesWith(http.StatusConflict, "country_closed"); err != nil {
		return err
	}

	return witness.API().Get(ctx, countries+"ZZ").RefusesWith(http.StatusNotFound, "country_not_found")
}

func hidesTheCause(ctx context.Context, witness Witness) error {
	answer := witness.API().Post(ctx, failures, `{"text":"hello"}`)
	if err := answer.RefusesWith(http.StatusInternalServerError, "internal"); err != nil {
		return err
	}

	for _, secret := range []string{outerFailure, innerFailure, "hello"} {
		if strings.Contains(answer.Body, secret) {
			return answer.Wrong("the answer shows %q", secret)
		}
	}

	return nil
}

func survivesAnUnwritableView(ctx context.Context, witness Witness) error {
	if err := witness.API().Get(ctx, unwritable).RefusesWith(http.StatusInternalServerError, "internal"); err != nil {
		return err
	}

	return witness.API().Post(ctx, visits, visitBody()).Is(http.StatusCreated)
}

func refusesAnotherFormat(ctx context.Context, witness Witness) error {
	send := func(format string) api.Answer {
		return witness.API().Send(ctx, api.Request{
			Method: http.MethodPost, Path: visits, Body: visitBody(), Headers: map[string]string{"Content-Type": format},
		})
	}

	for _, format := range []string{"text/plain", "application/x-www-form-urlencoded", "application/jsonx", ""} {
		if err := send(format).RefusesWith(http.StatusUnsupportedMediaType, "unsupported_media_type"); err != nil {
			return err
		}
	}

	return send("application/json; charset=utf-8").Is(http.StatusCreated)
}

func refusesToAnswerInAnotherFormat(ctx context.Context, witness Witness) error {
	ask := func(accepted string) api.Answer {
		return witness.API().Send(ctx, api.Request{
			Method: http.MethodGet, Path: countries + "FR", Headers: map[string]string{"Accept": accepted},
		})
	}

	for _, accepted := range []string{"text/html", "application/xml", "application/json;q=0"} {
		if err := ask(accepted).RefusesWith(http.StatusNotAcceptable, "not_acceptable"); err != nil {
			return err
		}
	}

	for _, accepted := range []string{"application/json", "*/*", "text/html, application/json;q=0.5"} {
		if err := ask(accepted).Is(http.StatusOK); err != nil {
			return err
		}
	}

	return nil
}

func sendsProtectiveHeaders(ctx context.Context, witness Witness) error {
	return checkEach(map[string]string{
		"success": countries + "FR",
		"404":     unknownPlace,
		"422":     countries + "france",
		"500":     unwritable,
	}, func(path string) error {
		answer := witness.API().Get(ctx, path)
		if err := answer.CheckHeader("Cache-Control", "no-store"); err != nil {
			return err
		}

		if err := answer.CheckHeader("X-Content-Type-Options", "nosniff"); err != nil {
			return err
		}

		if !strings.Contains(answer.Headers.Get("Strict-Transport-Security"), "max-age=") {
			return answer.Wrong("Strict-Transport-Security is missing in production")
		}

		return nil
	})
}
