package checks

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/orbelhq/conformance/api"
)

// smsRequests checks who receives a code by SMS.
func smsRequests() []Check {
	return append([]Check{
		{Says: "sends a code by SMS only to the countries of the project, read in the whole number",
			Rules: []string{"J28"}, Step: 11, Run: onSMSServer(sendsOnlyToTheCountriesOfTheProject)},
		{Says: "gives the same answer to a phone that nobody has, and sends it nothing",
			Rules: []string{"J26"}, Step: 11, Run: onSMSServer(sendsNoSMSToAStranger)},
		{Says: "refuses a phone that is not written whole, with the code of its country, or that is not a mobile",
			Rules: []string{"J28"}, Step: 11, Run: onSMSServer(refusesWrongPhones)},
	}, slices.Concat(smsLimits(), phoneChangeLimits())...)
}

// onEachRequestOfSMS runs a check with each address that sends a code to a phone.
func (s smsServer) onEachRequestOfSMS(ctx context.Context, run func(ask func(phone string) api.Answer) error) error {
	member, err := s.member().openSession(ctx)
	if err != nil {
		return err
	}

	return checkEach(map[string]func(string) api.Answer{
		"to sign in":      func(phone string) api.Answer { return s.askForSMS(ctx, phone) },
		"for a new phone": func(phone string) api.Answer { return member.askForNewPhone(ctx, phone) },
	}, run)
}

// sendsOnlyToTheCountriesOfTheProject compares countries that have the same calling code, +1.
func sendsOnlyToTheCountriesOfTheProject(ctx context.Context, server smsServer) error {
	refused := map[string]string{
		"the United States": "+12015550123", "Jamaica": "+18762101234", "Ghana": ghanaianPhone,
	}

	return server.onEachRequestOfSMS(ctx, func(ask func(string) api.Answer) error {
		served := errors.Join(
			ask(ivorianPhone).Is(http.StatusAccepted), ask(canadianPhone).Is(http.StatusAccepted),
			ask("+33612345678").Is(http.StatusAccepted),
		)

		return errors.Join(served, checkEach(refused, func(phone string) error {
			return ask(phone).RefusesWith(http.StatusUnprocessableEntity, "country_not_supported")
		}))
	})
}

func refusesWrongPhones(ctx context.Context, server smsServer) error {
	return server.onEachRequestOfSMS(ctx, func(ask func(string) api.Answer) error {
		return checkEach(map[string]string{
			"no country": "0707", "no number": "abc", "no plus sign": "2250123456789",
			"too short": "+22501", "too long": ivorianPhone + "0123",
			"a landline": "+33123456789", "a premium number": "+33891123456",
		}, func(phone string) error {
			return ask(phone).Blames("phone: invalid_phone")
		})
	})
}

func sendsNoSMSToAStranger(ctx context.Context, server smsServer) error {
	if err := server.givePhone(ctx, server.member(), ivorianPhone); err != nil {
		return err
	}

	var request codeRequest

	answer := server.askForSMS(ctx, canadianPhone)
	known, err := server.receiveSignInSMS(ctx, ivorianPhone)

	if err = errors.Join(answer.Read(http.StatusAccepted, &request), err); err != nil {
		return err
	}

	if len(request.ID) != len(known.requestID) || request.ExpiresAt.IsZero() {
		return answer.Wrong("the id does not look like %q, or the end is absent", known.requestID)
	}

	stranger := receivedCode{requestID: request.ID, digits: known.digits}

	return errors.Join(
		refusesAlike(server.signInWith(ctx, stranger), server.signInWith(ctx, known.wrong())),
		server.sentExactly(ctx, 0, canadianPhone),
	)
}

// asksForOneContact asks for a user who has both.
func asksForOneContact(ctx context.Context, server smsServer) error {
	if err := server.givePhone(ctx, server.member(), ivorianPhone); err != nil {
		return err
	}

	const toAddThePhone = 1

	mailed := len(server.triesFor(memberEmail))
	refused := checkEach(map[string]string{
		"both": objectOf(field("email", memberEmail), field("phone", ivorianPhone)), "neither": "{}",
	}, func(body string) error {
		return server.client.Post(ctx, otps, body).Blames("email: exactly_one_required", "phone: exactly_one_required")
	})

	return errors.Join(
		refused, server.sentExactly(ctx, toAddThePhone, ivorianPhone),
		checkCount("for the member", len(server.triesFor(memberEmail)), mailed),
	)
}
