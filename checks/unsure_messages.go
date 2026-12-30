package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"
)

// keepsTheCompanyOfAnUnsureMessage uses the line where each company has its turn: a core that forgets the company asks
// another one at the next try.
func keepsTheCompanyOfAnUnsureMessage(ctx context.Context, server notifier) error {
	return server.whileWorkerRuns(ctx, func() error {
		for number, failure := range []int{
			http.StatusInternalServerError, http.StatusBadGateway, http.StatusGatewayTimeout, lostAnswer,
		} {
			for _, company := range server.companies {
				company.willAnswerStatuses(failure, http.StatusOK)
			}

			if err := server.staysWithOneCompany(ctx, phoneNumber(anyCountry, number), 2); err != nil {
				return fmt.Errorf("when the company answers %d: %w", failure, err)
			}
		}

		return server.staysAfterAnotherRefusal(ctx)
	})
}

// staysAfterAnotherRefusal answers 503 to the second try: alone, this status sends a message to another company.
func (n notifier) staysAfterAnotherRefusal(ctx context.Context) error {
	for _, company := range n.companies {
		company.willAnswerStatuses(http.StatusInternalServerError, http.StatusServiceUnavailable, http.StatusOK)
	}

	return n.staysWithOneCompany(ctx, phoneNumber(anyCountry+"1", 1), 3)
}

// staysWithOneCompany ships an order, and wants this number of tries at one company, with the same key.
func (n notifier) staysWithOneCompany(ctx context.Context, phone string, tries int) error {
	if err := n.shipTo(ctx, phone); err != nil {
		return err
	}

	return n.waitForTriesOfOneCompany(ctx, phone, tries)
}

func (n notifier) waitForTriesOfOneCompany(ctx context.Context, phone string, tries int) error {
	_, err := n.waitForSMS(ctx, tries, phone)
	err = errors.Join(err, sleep(ctx, quietTime))
	sent, readErr := n.smsTo(phone)

	if err = errors.Join(err, readErr); err != nil {
		return err
	}

	if len(sent) != tries {
		return fmt.Errorf("the SMS was sent %d times, expected %d", len(sent), tries)
	}

	for _, one := range sent {
		if one.key == "" || one.key != sent[0].key || one.company != sent[0].company {
			return fmt.Errorf(
				"the tries went to the companies %s, and one has the key %q after %q",
				companiesOf(sent), one.key, sent[0].key,
			)
		}
	}

	return nil
}

// keepsTheCompanyAfterADeath kills the worker during a call: nobody knows what the company did.
func keepsTheCompanyAfterADeath(ctx context.Context, server notifier) error {
	phone := phoneNumber(anyCountry, 1)

	for _, company := range server.companies {
		company.willWait(longerThanAnyLimit)
	}

	if err := server.shipTo(ctx, phone); err != nil {
		return err
	}

	err := server.whileWorkerRuns(ctx, func() error {
		_, err := server.waitForSMS(ctx, 1, phone)

		return err
	})
	if err != nil {
		return err
	}

	for _, company := range server.companies {
		company.willWait(0)
	}

	return server.whileWorkerRuns(ctx, func() error { return server.waitForTriesOfOneCompany(ctx, phone, 2) })
}

// waitsForThePausedCompany makes the first company fail once for a message, then refuse the next ones until the core
// no longer calls it. These go to the second company, and the first message waits.
func waitsForThePausedCompany(ctx context.Context, server notifier) error {
	const beforeTheNextTry = "15"

	first, unsure := server.companies[0], phoneNumber(failoverCountry, 0)
	first.willAnswerStatuses(http.StatusInternalServerError).willAskToWait(beforeTheNextTry)

	return server.whileWorkerRuns(ctx, func() error {
		if err := server.goesTo(ctx, unsure, "0"); err != nil {
			return err
		}

		first.willAnswerStatuses(http.StatusServiceUnavailable)

		others := phonesOf(failoverCountry+"1", failuresBeforePause)
		if _, err := server.shipTogether(ctx, others); err != nil {
			return err
		}

		received := len(first.calls())
		first.willAnswerStatuses(http.StatusOK)

		return errors.Join(
			sleep(ctx, callPause-5*time.Second), first.receivedExactly(received),
			server.waitForTriesOfOneCompany(ctx, unsure, 2),
		)
	})
}
