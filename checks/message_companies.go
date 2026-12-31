package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
)

func messageCompanies() []Check {
	return []Check{
		{Says: "gives each company its turn, with two workers",
			Rules: []string{"B36"}, Step: 10, Run: onNotifier(givesEachCompanyItsTurn)},
		{Says: "counts the turns of the companies in Redis when the limits are there",
			Rules: []string{"B36"}, Step: 10, Run: redisStore().behindAProxy(countsTheTurnsInRedis)},
		{Says: "shares the messages between the companies as the project says",
			Rules: []string{"B38"}, Step: 10, Run: onNotifier(sharesAsTheProjectSays)},
		{Says: "shares the turns of a stopped company between the others, by their weights",
			Rules: []string{"B39"}, Step: 10, Run: onNotifier(sharesTheTurnsOfAStoppedCompany)},
		{Says: "asks another company at once when the first one refuses to work",
			Rules: []string{"B37"}, Step: 10, Run: onNotifier(asksAnotherCompanyAtOnce)},
		{Says: "sets a wrong message aside, and asks no other company",
			Rules: []string{"B37", "F10"}, Step: 10, Run: onNotifier(setsAWrongMessageAside)},
		{Says: "keeps the company that may have sent a message, and its Idempotency-Key",
			Rules: []string{"B37", "B36", "F7"}, Step: 10, Run: onNotifier(keepsTheCompanyOfAnUnsureMessage)},
		{Says: "keeps the company that may have sent a message after the death of a worker",
			Rules: []string{"B37", "F7"}, Step: 10, Run: onNotifier(keepsTheCompanyAfterADeath)},
		{Says: "waits for the company that may have sent a message, even when it no longer calls it",
			Rules: []string{"B37", "B39"}, Step: 10, Run: onNotifier(waitsForThePausedCompany)},
	}
}

// phonesOf gives a number to each person of a country.
func phonesOf(country string, people int) []string {
	phones := make([]string, people)
	for person := range phones {
		phones[person] = phoneNumber(country, person)
	}

	return phones
}

// shipOneByOne waits for each SMS before the next order, and gives them all.
func (n notifier) shipOneByOne(ctx context.Context, phones ...string) ([]sentMessage, error) {
	sent := make([]sentMessage, 0, len(phones))

	for _, phone := range phones {
		before, err := n.smsTo(phone)
		if err = errors.Join(err, n.shipTo(ctx, phone)); err != nil {
			return nil, err
		}

		found, err := n.waitForSMS(ctx, len(before)+1, phone)
		if err != nil {
			return nil, err
		}

		sent = append(sent, found[len(before)])
	}

	return sent, nil
}

func givesEachCompanyItsTurn(ctx context.Context, server notifier) error {
	return server.whileWorkerRuns(ctx, func() error {
		return server.whileWorkerRuns(ctx, func() error {
			if err := server.givesTurns(ctx, phonesOf(anyCountry, 9)); err != nil {
				return err
			}

			sent, err := server.shipTogether(ctx, phonesOf(anyCountry+"1", 18))

			return errors.Join(err, receivedShares(sent, 0, 6, 6, 6))
		})
	})
}

func (n notifier) givesTurns(ctx context.Context, phones []string) error {
	sent, err := n.shipOneByOne(ctx, phones...)
	if err != nil {
		return err
	}

	for place, message := range sent {
		if expected := (sent[0].company + place) % len(n.companies); message.company != expected {
			return fmt.Errorf("the companies had their turns in the order %s", companiesOf(sent))
		}
	}

	return nil
}

func countsTheTurnsInRedis(ctx context.Context, witness Witness, redis proxiedStore) error {
	settings := redis.chosenBy("RATE_LIMIT_STORE")
	run := func(ctx context.Context, server notifier) error { return server.beginsTheTurnsAgain(ctx, redis) }

	return onWitnessIn("notifications", onSQLiteProject(startNotifier(settings, run)))(ctx, witness)
}

// beginsTheTurnsAgain empties Redis after the turn of the first company: the count begins again only when it is there.
func (n notifier) beginsTheTurnsAgain(ctx context.Context, redis proxiedStore) error {
	return n.whileWorkerRuns(ctx, func() error {
		before, err := n.shipOneByOne(ctx, phoneNumber(anyCountry, 1))
		err = errors.Join(err, redis.loseEverything(ctx))
		after, sendErr := n.shipOneByOne(ctx, phoneNumber(anyCountry, 2))

		if err = errors.Join(err, sendErr); err == nil && before[0].company != after[0].company {
			err = errors.New("the turns went on without what Redis held")
		}

		return err
	})
}

// sharesAsTheProjectSays reads the lines of the witness whose companies ask for no token. +2257 is in the line of
// `failover` and in the one of the weights: the first line counts.
func sharesAsTheProjectSays(ctx context.Context, server notifier) error {
	return server.whileWorkerRuns(ctx, func() error {
		backedUp, err := server.shipTogether(ctx, phonesOf(failoverCountry+"7", 6))
		weighted, weightedErr := server.shipTogether(ctx, phonesOf(weightedCountry, 12))

		if err = errors.Join(err, weightedErr); err != nil {
			return err
		}

		return errors.Join(
			receivedShares(backedUp, 0, 6, 0, 0), receivedShares(weighted, 0, 6, 4, 2), server.keepsOneCompanyForEach(ctx),
		)
	})
}

// receivedShares counts the messages of each company, and accepts this difference.
func receivedShares(sent []sentMessage, difference int, expected ...int) error {
	counts := make([]int, len(expected))
	for _, message := range sent {
		counts[message.company]++
	}

	for company, count := range counts {
		if count < expected[company]-difference || count > expected[company]+difference {
			return fmt.Errorf("the companies received %d messages, expected %d", counts, expected)
		}
	}

	return nil
}

// keepsOneCompanyForEach writes twice to each person. There are enough people for them to have more than one company.
func (n notifier) keepsOneCompanyForEach(ctx context.Context) error {
	people := phonesOf(stickyCountry, 15)

	sent, err := n.shipTogether(ctx, append(people, people...))
	if err != nil {
		return err
	}

	companies, used := map[string]int{}, map[int]bool{}

	for _, message := range sent {
		used[message.company] = true

		if first, isKnown := companies[message.To]; isKnown && first != message.company {
			return fmt.Errorf("the same person had the companies %d and %d", first, message.company)
		}

		companies[message.To] = message.company
	}

	if len(used) == 1 {
		return errors.New("one company received the messages of everybody")
	}

	return nil
}

// sharesTheTurnsOfAStoppedCompany has enough messages to tell an equal share from a share by weight. The weights of the
// witness are 3, 2 and 1.
func sharesTheTurnsOfAStoppedCompany(ctx context.Context, server notifier) error {
	server.companies[0].willAnswerStatuses(http.StatusServiceUnavailable)

	return server.whileWorkerRuns(ctx, func() error {
		equal, err := server.shipTogether(ctx, phonesOf(anyCountry, 18))
		weighted, weightedErr := server.shipTogether(ctx, phonesOf(weightedCountry, 36))

		return errors.Join(
			err, weightedErr, receivedShares(equal, 1, 0, 9, 9), receivedShares(weighted, 2, 0, 24, 12),
		)
	})
}

// shipTogether gives only the SMS that a company accepted, one for each order.
func (n notifier) shipTogether(ctx context.Context, phones []string) ([]sentMessage, error) {
	if err := n.shipTo(ctx, phones...); err != nil {
		return nil, err
	}

	var accepted []sentMessage

	err := askUntilRight(ctx, func() error {
		sent, err := n.smsTo(phones...)
		accepted = slices.DeleteFunc(sent, func(one sentMessage) bool { return one.status != http.StatusOK })

		if err == nil && len(accepted) != len(phones) {
			err = fmt.Errorf("the companies accepted %d SMS, expected %d", len(accepted), len(phones))
		}

		return err
	})

	return accepted, err
}
