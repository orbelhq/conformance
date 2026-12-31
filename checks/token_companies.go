package checks

import (
	"context"
	"fmt"
	"net/http"
)

func tokenCompanies() []Check {
	return []Check{
		{Says: "asks another company at once when the first one gives a token, then refuses the message",
			Rules: []string{"B37"}, Step: 10, Run: onNotifier(asksAnotherCompanyAfterAToken)},
		{Says: "keeps the company that gave a token, then may have sent the message",
			Rules: []string{"B37"}, Step: 10, Run: onNotifier(keepsTheCompanyAfterAToken)},
	}
}

// withCompaniesOfTokenCountry gives the companies of this line of the witness: the first one gives a token, the other
// one does not.
func (n notifier) withCompaniesOfTokenCountry() notifier {
	n.companies = []*calledService{n.tokenCompany, n.companies[0]}

	return n
}

// asksAnotherCompanyAfterAToken makes each refusal ask for a longer wait than the check.
func asksAnotherCompanyAfterAToken(ctx context.Context, server notifier) error {
	server = server.withCompaniesOfTokenCountry()
	server.tokenCompany.willAskToWait("120")

	return server.whileWorkerRuns(ctx, func() error {
		for person, refusal := range clearRefusals() {
			server.tokenCompany.willAnswerStatuses(http.StatusOK, refusal)

			if err := server.goesTo(ctx, phoneNumber(tokenCountry, person), "0 1"); err != nil {
				return fmt.Errorf("when the company gives a token, then answers %d: %w", refusal, err)
			}
		}

		return nil
	})
}

// keepsTheCompanyAfterAToken answers 503 to the second try of the message: alone, this status sends it to another
// company.
func keepsTheCompanyAfterAToken(ctx context.Context, server notifier) error {
	server = server.withCompaniesOfTokenCountry()

	return server.whileWorkerRuns(ctx, func() error {
		for person, failure := range []int{http.StatusInternalServerError, lostAnswer} {
			server.tokenCompany.willAnswerStatuses(
				http.StatusOK, failure, http.StatusOK, http.StatusServiceUnavailable, http.StatusOK,
			)

			if err := server.staysWithOneCompany(ctx, phoneNumber(tokenCountry, person), 3); err != nil {
				return fmt.Errorf("when the company gives a token, then answers %d: %w", failure, err)
			}
		}

		return nil
	})
}
