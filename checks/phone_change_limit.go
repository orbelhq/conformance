package checks

import (
	"context"
	"errors"
	"net/http"
	"time"
)

func phoneChangeLimits() []Check {
	return onEachDatabaseWithSMS(
		Check{
			Says:  "refuses the 11th request of a user for a new phone in a day, SMS sent or not, and still serves the others",
			Rules: []string{"J28"}, Step: 11,
		},
		limitsThePhoneChangesOfAUser,
	)
}

// takenPhone belongs to the teammate.
const takenPhone = "+14165550199"

// limitsThePhoneChangesOfAUser stays under the SMS that the whole project can send in a day.
func limitsThePhoneChangesOfAUser(ctx context.Context, server smsServer) error {
	const (
		day        = 24 * time.Hour
		most       = 10
		withSMS    = 2
		withoutSMS = 4
		left       = most - withSMS - withoutSMS
		ofTeammate = 2
	)

	teammate, err := server.addTeammateWithPhone(ctx, takenPhone)
	if err = errors.Join(err, server.givePhone(ctx, server.member(), ivorianPhone)); err != nil {
		return err
	}

	member, err := server.member().openSession(ctx)
	err = errors.Join(err, member.askForNewPhone(ctx, takenPhone).Is(http.StatusAccepted))

	for range withoutSMS {
		err = errors.Join(err, member.askForNewPhone(ctx, ghanaianPhone).
			RefusesWith(http.StatusUnprocessableEntity, "country_not_supported"))
	}

	err = errors.Join(err, member.asksForNewPhonesTogether(ctx, newCanadianPhones(0, 2*left), left))
	again, signInErr := server.member().openSession(ctx)

	return errors.Join(
		err, signInErr, isRateLimitedFor(again.askForNewPhone(ctx, canadianPhone), day),
		teammate.askForNewPhone(ctx, canadianPhone).Is(http.StatusAccepted),
		server.sentInAll(ctx, withSMS+left+ofTeammate),
	)
}

// addTeammateWithPhone signs in again: a new phone ends the sessions.
func (s smsServer) addTeammateWithPhone(ctx context.Context, phone string) (user, error) {
	teammate, _, err := s.createTeammate(ctx)
	if err = errors.Join(err, s.givePhone(ctx, teammate, phone)); err != nil {
		return teammate, err
	}

	return teammate.openSession(ctx)
}
