package checks

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/orbelhq/conformance/api"
)

func smsCodes() []Check {
	return slices.Concat(
		[]Check{
			{Says: "refuses the right code of an SMS after 5 wrong tries",
				Rules: []string{"J23"}, Step: 11, Run: onSMSServer(refusesTheSixthTryOfAnSMS)},
			{Says: "sends 10 codes per hour to a phone for one address",
				Rules: []string{"J27"}, Step: 11, Run: onSMSServer(limitsTheCodesOfAPhone)},
		},
		onEachDatabaseWithSMS(
			Check{Says: "opens one session with a code that arrives by SMS", Rules: []string{"J21", "J23"}, Step: 11},
			signsInOnceWithAnSMS,
		),
	)
}

func onEachDatabaseWithSMS(check Check, run func(context.Context, smsServer) error) []Check {
	return eachOn(onSMSWitness, onEachDatabase(check, withSMSServer(nil, whileCodesLeave(run))))
}

func signsInOnceWithAnSMS(ctx context.Context, server smsServer) error {
	err := server.givePhone(ctx, server.member(), ivorianPhone)
	if err != nil {
		return err
	}

	code, err := server.receiveSignInSMS(ctx, ivorianPhone)
	if err != nil {
		return err
	}

	opened := 0

	for _, answer := range atOnce(triesPerCode, func() api.Answer { return server.signInWith(ctx, code) }) {
		if answer.Is(http.StatusCreated) != nil {
			err = errors.Join(err, isWrongCode(answer))

			continue
		}

		opened++
		member, tokenErr := server.member().withTokenOf(answer)
		err = errors.Join(err, tokenErr, member.isSignedInBy(ctx, "sms_otp"))
	}

	return errors.Join(err, onlyOneOpened(opened))
}

func refusesTheSixthTryOfAnSMS(ctx context.Context, server smsServer) error {
	err := server.givePhone(ctx, server.member(), ivorianPhone)
	code, codeErr := server.receiveSignInSMS(ctx, ivorianPhone)

	if err = errors.Join(err, codeErr); err != nil {
		return err
	}

	return errors.Join(server.sendWrongCodes(ctx, code, triesPerCode), isWrongCode(server.signInWith(ctx, code)))
}

// limitsTheCodesOfAPhone counts the codes of the two uses together.
func limitsTheCodesOfAPhone(ctx context.Context, server smsServer) error {
	member, err := server.member().openSession(ctx)
	if err != nil {
		return err
	}

	for range codesPerContactAndAddress / 2 {
		err = errors.Join(
			err, server.askForSMS(ctx, ivorianPhone).Is(http.StatusAccepted),
			member.askForNewPhone(ctx, ivorianPhone).Is(http.StatusAccepted),
		)
	}

	return errors.Join(
		err,
		isRateLimitedFor(server.askForSMS(ctx, ivorianPhone), time.Hour),
		isRateLimitedFor(member.askForNewPhone(ctx, ivorianPhone), time.Hour),
		server.askForSMS(ctx, canadianPhone).Is(http.StatusAccepted),
	)
}
