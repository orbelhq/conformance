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
			Says:  "lets a user ask for a new phone 10 times in a day, even when no SMS leaves, and other users go on",
			Rules: []string{"J28"}, Step: 11,
		},
		limitsThePhoneChangesOfAUser,
	)
}

// limitsThePhoneChangesOfAUser stays under the SMS that the whole project can send in a day.
func limitsThePhoneChangesOfAUser(ctx context.Context, server smsServer) error {
	const (
		day         = 24 * time.Hour
		most        = 10
		withoutSMS  = 6
		withSMS     = most - withoutSMS
		ofTeammates = 1
	)

	member, err := server.member().openSession(ctx)
	teammate, teammateErr := server.addTeammate(ctx)

	if err = errors.Join(err, teammateErr); err != nil {
		return err
	}

	for range withoutSMS {
		err = errors.Join(err, member.askForNewPhone(ctx, ghanaianPhone).
			RefusesWith(http.StatusUnprocessableEntity, "country_not_supported"))
	}

	err = errors.Join(err, member.changesPhoneOnly(ctx, withSMS, newCanadianPhones(0, 2*withSMS)))
	again, signInErr := server.member().openSession(ctx)

	return errors.Join(
		err, signInErr, isRateLimitedFor(again.askForNewPhone(ctx, ivorianPhone), day),
		teammate.askForNewPhone(ctx, ivorianPhone).Is(http.StatusAccepted),
		server.sentInAll(ctx, withSMS+ofTeammates),
	)
}
