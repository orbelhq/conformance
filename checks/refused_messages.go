package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/orbelhq/conformance/program"
)

// asksAnotherCompanyAtOnce makes each refusal ask for a longer wait than the check.
func asksAnotherCompanyAtOnce(ctx context.Context, server notifier) error {
	const lastPerson = 9

	first := server.companies[0]

	return server.whileWorkerRuns(ctx, func() error {
		if err := server.beginsAgainWithTheFirstCompany(ctx); err != nil {
			return err
		}

		first.willAskToWait("120")

		for number, status := range clearRefusals() {
			first.willAnswerStatuses(status)

			if err := server.goesTo(ctx, phoneNumber(failoverCountry, number), "0 1"); err != nil {
				return fmt.Errorf("when the first company answers %d: %w", status, err)
			}
		}

		first.Close()

		if err := server.goesTo(ctx, phoneNumber(failoverCountry, lastPerson), "1"); err != nil {
			return fmt.Errorf("when the first company cannot be reached: %w", err)
		}

		return nil
	})
}

// clearRefusals are the statuses of a company that sent nothing for sure.
func clearRefusals() []int {
	return []int{
		http.StatusUnauthorized, http.StatusPaymentRequired, http.StatusForbidden, http.StatusTooManyRequests,
		http.StatusServiceUnavailable,
	}
}

// beginsAgainWithTheFirstCompany makes both companies refuse the first try: none of them can have sent the message.
func (n notifier) beginsAgainWithTheFirstCompany(ctx context.Context) error {
	n.companies[0].willAnswerStatuses(http.StatusServiceUnavailable, http.StatusOK)
	n.companies[1].willAnswerStatuses(http.StatusServiceUnavailable, http.StatusOK)

	if err := n.goesTo(ctx, phoneNumber(failoverCountry+"1", 1), "0 1 0"); err != nil {
		return fmt.Errorf("when both companies refuse: %w", err)
	}

	return nil
}

// goesTo ships an order, and wants its SMS at these companies, in this order.
func (n notifier) goesTo(ctx context.Context, phone, companies string) error {
	if err := n.shipTo(ctx, phone); err != nil {
		return err
	}

	_, err := n.waitForSMS(ctx, len(strings.Fields(companies)), phone)
	if err = errors.Join(err, sleep(ctx, quietTime)); err != nil {
		return err
	}

	return n.wentTo(phone, companies)
}

func (n notifier) wentTo(phone, companies string) error {
	sent, err := n.smsTo(phone)
	if err == nil && companiesOf(sent) != companies {
		err = fmt.Errorf("the SMS went to the companies %q, expected %q", companiesOf(sent), companies)
	}

	return err
}

// setsAWrongMessageAside waits once for the two orders, long enough for a core that would try again by itself.
func setsAWrongMessageAside(ctx context.Context, server notifier) error {
	server.companies[0].willAnswerStatuses(http.StatusBadRequest, http.StatusUnprocessableEntity, http.StatusOK)

	first, second := phoneNumber(failoverCountry, 1), phoneNumber(failoverCountry, 2)

	return server.whileWorkerRuns(ctx, func() error {
		err := errors.Join(
			server.goesTo(ctx, first, "0"), server.goesTo(ctx, second, "0"), sleep(ctx, timeForNewTries),
			server.wentTo(first, "0"), server.wentTo(second, "0"), server.showsJobsOf(ctx, shippedNotification),
			server.succeeds(ctx, program.RetryJobs),
		)
		if err != nil {
			return err
		}

		_, err = server.waitForSMS(ctx, 4, first, second)

		return errors.Join(err, server.wentTo(first, "0 0"), server.wentTo(second, "0 0"))
	})
}
