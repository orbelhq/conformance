package checks

import (
	"context"
	"errors"
	"net/http"
)

const (
	phones = "/v1/phones"

	phoneOfUnknownCompany = "secret-of-the-tablet"
)

func unknownCompanies() []Check {
	return []Check{
		{Says: "reads the phones that the project keeps, without a table and an address for the devices",
			Rules: []string{"B32", "B33"}, Step: 10, Run: onOwnPhones(readsThePhonesOfTheProject)},
		{Says: "tells the project to forget a phone that the company does not know any more",
			Rules: []string{"B33"}, Step: 10, Run: onOwnPhones(tellsToForgetAPhone)},
		{Says: "skips a phone of the project whose company is unknown, and says it in the logs",
			Rules: []string{"B33", "B29"}, Step: 10, Run: onOwnPhones(skipsAPhoneThatTheProjectKeeps)},
		{Says: "sends a push by the company of each phone that the project keeps, and skips a phone without one",
			Rules: []string{"B32", "B33", "B29"}, Step: 10, Run: onWitnessIn(
				"push/own-phones-and-two-companies", onSQLiteProject(withPushServer(nil, asksEachCompanyForItsPhones)),
			)},
		{Says: "skips a device whose company the project removed, and says it in the logs",
			Rules: []string{"B33", "B29"}, Step: 10, Run: skipsADeviceOfARemovedCompany},
	}
}

// onOwnPhones gives a check the project that keeps the phones itself, with one company of pushes.
func onOwnPhones(run func(context.Context, pushServer, user) error) func(context.Context, Witness) error {
	return onWitnessIn("push/own-phones", onSQLiteProject(withPushServer(nil, run)))
}

func (u user) keepPhone(ctx context.Context, deviceID string, more ...string) error {
	body := field("deviceId", deviceID)
	for _, one := range more {
		body += "," + one
	}

	return u.send(ctx, http.MethodPost, phones, "{"+body+"}").Is(http.StatusNoContent)
}

func readsThePhonesOfTheProject(ctx context.Context, server pushServer, member user) error {
	return errors.Join(
		hasNoAddressForDevices(ctx, server.accountServer, member),
		member.keepPhone(ctx, "phone"), member.keepPhone(ctx, "watch", field("provider", "alpha")),
		server.reachesOnly(ctx, member, "phone", "watch"),
	)
}

func tellsToForgetAPhone(ctx context.Context, server pushServer, member user) error {
	deviceIDs := []string{"laptop", "phone", "watch"}

	var failures []error
	for _, deviceID := range deviceIDs {
		failures = append(failures, member.keepPhone(ctx, deviceID))
	}

	return errors.Join(append(failures, server.forgetsUnknownDevices(ctx, member, deviceIDs...))...)
}

func skipsAPhoneThatTheProjectKeeps(ctx context.Context, server pushServer, member user) error {
	return errors.Join(
		member.keepPhone(ctx, "phone"), member.keepPhone(ctx, phoneOfUnknownCompany, field("provider", "beta")),
		server.skipsThePhoneOfUnknownCompany(ctx, member, "phone"),
	)
}

// skipsThePhoneOfUnknownCompany wants one push on each of the other devices of this user, and one line in the logs that
// does not name the skipped phone.
func (s pushServer) skipsThePhoneOfUnknownCompany(ctx context.Context, owner user, others ...string) error {
	return errors.Join(
		s.reachesOnly(ctx, owner, others...),
		waitForLines(ctx, s.worker, eventLines{"push.provider_unknown", "warn", 1}), s.waitForNoJob(ctx),
		hidesEach("the logs of the worker", s.worker.Output.Text(), phoneOfUnknownCompany),
	)
}

// asksEachCompanyForItsPhones also keeps a phone without its company: with two of them, nobody knows which one it is.
func asksEachCompanyForItsPhones(ctx context.Context, server pushServer, member user) error {
	err := errors.Join(
		member.keepPhone(ctx, "phone", field("provider", "alpha")),
		member.keepPhone(ctx, "watch", field("provider", "beta")), member.keepPhone(ctx, phoneOfUnknownCompany),
		server.skipsThePhoneOfUnknownCompany(ctx, member, "phone", "watch"),
	)

	for number, deviceID := range []string{"phone", "watch"} {
		sent, readErr := messagesOf(number, server.companies[number])
		err = errors.Join(err, readErr, wentToEach(sent, []string{deviceID}))
	}

	return err
}

// skipsADeviceOfARemovedCompany starts the project with two companies, then the one with the first company only.
func skipsADeviceOfARemovedCompany(ctx context.Context, witness Witness) error {
	var member user

	before := func(ctx context.Context, server pushServer, created user) error {
		member = created

		other, err := member.openSession(ctx)

		return errors.Join(
			err, member.sendDeviceOf(ctx, "alpha", "phone").Is(http.StatusNoContent),
			other.sendDeviceOf(ctx, "beta", phoneOfUnknownCompany).Is(http.StatusNoContent),
			server.reachesOnly(ctx, member, "phone", phoneOfUnknownCompany),
		)
	}

	after := func(ctx context.Context, server pushServer) error {
		member.client = server.client

		return server.skipsThePhoneOfUnknownCompany(ctx, member, "phone")
	}

	return onSameDatabase(
		startOf{"push/two-companies", withPushServer(nil, before)},
		startOf{"push", withPushServerWithoutMember(nil, after)},
	)(ctx, witness)
}
