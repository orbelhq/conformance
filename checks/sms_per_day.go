package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

const (
	// smsPerDay is what the witnesses `auth/sms` and `auth/new-accounts` write on their line.
	smsPerDay = 12
	// The day still allows this number when the requests arrive together.
	smsLeft = 3
)

func smsLimits() []Check {
	return onEachDatabaseWithSMS(
		Check{
			Says:  "sends no more codes by SMS than the project allows in a day, and counts only those that leave",
			Rules: []string{"J28"}, Step: 11,
		},
		limitsTheSMSOfADay,
	)
}

func limitsTheSMSOfADay(ctx context.Context, server smsServer) error {
	err := errors.Join(
		server.askForStrangers(ctx),
		server.givePhone(ctx, server.member(), ivorianPhone), server.givePhone(ctx, server.member(), canadianPhone),
	)
	member, code, codeErr := server.receiveNewPhoneCode(ctx, server.member(), newCanadianPhone(0))

	if err = errors.Join(err, codeErr); err != nil {
		return err
	}

	const alreadySent = 3
	for number := range smsPerDay - smsLeft - alreadySent {
		err = errors.Join(err, member.askForNewPhone(ctx, newCanadianPhone(1+number)).Is(http.StatusAccepted))
	}

	return errors.Join(
		err,
		member.asksForMoreThanTheDayAllows(ctx),
		server.sendsNoMoreCode(ctx, member),
		// The SMS to the old phone does not count in the day.
		server.sentInAll(ctx, smsPerDay+1),
		member.confirmPhone(ctx, code).Is(http.StatusNoContent),
		server.sentInAll(ctx, smsPerDay+2),
	)
}

func newCanadianPhone(number int) string { return fmt.Sprintf("+141655501%02d", number) }

// askForStrangers asks for codes that never leave: nobody has these phones.
func (s smsServer) askForStrangers(ctx context.Context) error {
	const strangers = 4

	var failures []error
	for number := range strangers {
		failures = append(failures, s.askForSMS(ctx, newCanadianPhone(number)).Is(http.StatusAccepted))
	}

	return errors.Join(failures...)
}

// asksForMoreThanTheDayAllows asks at the same time for twice as many codes as the day still allows.
func (u user) asksForMoreThanTheDayAllows(ctx context.Context) error {
	phones := make(chan string, 2*smsLeft)
	for number := range cap(phones) {
		phones <- newCanadianPhone(smsPerDay + number)
	}

	answers := atOnce(cap(phones), func() api.Answer { return u.askForNewPhone(ctx, <-phones) })

	accepted, err := countOf(answers, http.StatusAccepted, http.StatusTooManyRequests)
	if accepted != smsLeft {
		err = errors.Join(err, fmt.Errorf("%d codes were accepted together, expected %d", accepted, smsLeft))
	}

	return err
}

// sendsNoMoreCode refuses the owner of a phone, and a stranger too.
func (s smsServer) sendsNoMoreCode(ctx context.Context, member user) error {
	const day = 24 * time.Hour

	return checkEach(map[string]api.Answer{
		"a known phone":    s.askForSMS(ctx, canadianPhone),
		"an unknown phone": s.askForSMS(ctx, newCanadianPhone(smsPerDay)),
		"a new phone":      member.askForNewPhone(ctx, newCanadianPhone(smsPerDay)),
	}, func(answer api.Answer) error {
		lines, err := s.process.Output.WaitForRequestLines(ctx, answer.RequestID)
		isLogged := func(line program.Line) bool { return line.Is("excess_rate_limit_exceeded", "warn") }

		if !slices.ContainsFunc(lines, isLogged) {
			err = errors.Join(err, answer.Wrong("the logs have no line excess_rate_limit_exceeded"))
		}

		return errors.Join(isRateLimitedFor(answer, day), err)
	})
}

// sentInAll counts the SMS for all the phones.
func (s smsServer) sentInAll(ctx context.Context, count int) error {
	err := askUntilRight(ctx, func() error { return s.company.receivedAtLeast(count) })

	return errors.Join(err, sleep(ctx, quietTime), s.company.receivedExactly(count))
}
