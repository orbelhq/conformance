package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/orbelhq/conformance/api"
)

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
