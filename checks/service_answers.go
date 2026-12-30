package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/orbelhq/conformance/api"
)

// deliveryView is what the witness read in the answer of a service.
type deliveryView struct {
	TrackingNumber string `json:"trackingNumber"`
	Grams          int    `json:"grams"`
	Note           string `json:"note"`
}

// deliveryAnswer is an answer of the service, and what the witness must read in it.
type deliveryAnswer struct {
	body     string
	expected deliveryView
}

func (s callingServer) readDelivery(ctx context.Context, body string) api.Answer {
	return s.client.Get(ctx, "/v1/deliveries?url="+s.services[0].willAnswerBody(body).URL)
}

func readsAnswersByField(ctx context.Context, server callingServer) error {
	complete := deliveryView{"A1", 5, "left"}

	return errors.Join(
		checkEach(map[string]deliveryAnswer{
			"the names of the service": {`{"tracking_number":"A1","grams":5,"note":"left"}`, complete},
			"the names of the project": {`{"trackingNumber":"A1","grams":5,"note":"left"}`, complete},
			"a field that is unknown":  {`{"trackingNumber":"A1","grams":5,"note":"left","color":{"a":[1]}}`, complete},
			"no optional field":        {`{"trackingNumber":"A1","grams":5}`, deliveryView{"A1", 5, ""}},
		}, func(one deliveryAnswer) error {
			var delivery deliveryView

			answer := server.readDelivery(ctx, one.body)

			err := answer.Read(http.StatusOK, &delivery)
			if err == nil && delivery != one.expected {
				err = answer.Wrong("the witness read %+v, expected %+v", delivery, one.expected)
			}

			return err
		}),
		checkEach(map[string]string{
			"a field that is missing":  `{"trackingNumber":"A1"}`,
			"a text for a number":      `{"trackingNumber":"A1","grams":"heavy"}`,
			"a number for a text":      `{"trackingNumber":7,"grams":5}`,
			"nothing for a number":     `{"trackingNumber":"A1","grams":null}`,
			"a list for an object":     `[]`,
			"a text that is not JSON":  `<html>`,
			"an answer without a body": "",
		}, func(body string) error { return isInternalError(server.readDelivery(ctx, body)) }),
	)
}

func limitsTheSizeOfAnswers(ctx context.Context, server callingServer) error {
	const most = 1 << 20

	call := serviceCall{method: http.MethodPost}
	whole := callView{http.StatusOK, strings.Repeat("a", most)}
	full := server.services[0].willAnswerBody(whole.Body)
	tooLong := server.services[1].willAnswerBody(strings.Repeat("a", most+1))

	return errors.Join(
		whole.isIn(server.ask(ctx, full, call)), isInternalError(server.ask(ctx, tooLong, call)),
	)
}

// translatesTheRefusalsOfAService follows the table « Services externes » of the page « Briques communes ». A 302 goes
// to the first service, which must receive no call.
func translatesTheRefusalsOfAService(ctx context.Context, server callingServer) error {
	refusals := map[int]func(api.Answer) error{
		http.StatusFound: isInternalError, http.StatusBadRequest: isInternalError, http.StatusNotFound: isInternalError,
		http.StatusConflict: isInternalError, http.StatusGone: isInternalError,
		http.StatusUnprocessableEntity: isInternalError,
		http.StatusInternalServerError: isInternalError, http.StatusBadGateway: isInternalError,
		http.StatusGatewayTimeout: isInternalError,
		http.StatusUnauthorized:   isServiceUnavailable, http.StatusPaymentRequired: isServiceUnavailable,
		http.StatusForbidden: isServiceUnavailable, http.StatusTooManyRequests: isServiceUnavailable,
		http.StatusServiceUnavailable: isServiceUnavailable,
	}
	first, others := server.services[0], server.services[1:]

	var failures []error

	for status, isRight := range refusals {
		service := others[len(failures)].willAnswerStatuses(status).willRedirect(first.URL)

		err := isRight(server.ask(ctx, service, serviceCall{method: http.MethodPost}))
		if err != nil {
			err = fmt.Errorf("the service answered %d: %w", status, err)
		}

		failures = append(failures, err)
	}

	unknown := serviceCall{method: http.MethodPost}.to("https://service.invalid/")

	return errors.Join(append(
		failures, first.receivedExactly(0), isServiceUnavailable(server.client.Post(ctx, callsAddress, unknown)),
	)...)
}

func isInternalError(answer api.Answer) error {
	return answer.RefusesWith(http.StatusInternalServerError, "internal")
}
