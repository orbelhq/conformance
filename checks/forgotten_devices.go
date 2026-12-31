package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/program"
)

func forgottenDevices() []Check {
	return []Check{
		{Says: "sends nothing to a device once its session ends, in each way that a user can end it",
			Rules: []string{"B33"}, Step: 10, Run: onPushServer(followsTheSession)},
		{Says: "sends nothing to a device once its session ends, with the sessions in Redis",
			Rules: []string{"B33", "J12"}, Step: 10, Run: redisStore().behindAProxy(
				func(ctx context.Context, witness Witness, redis proxiedStore) error {
					run := withPushServer(redis.chosenBy("SESSION_STORE"), followsTheSession)

					return onPushWitness(onSQLiteProject(run))(ctx, witness)
				},
			)},
		{Says: "sends nothing to a device whose session lasted its days",
			Rules: []string{"B33", "J3"}, Step: 10, Run: onPushWitness(onPostgreSQLProject(leavesAnExpiredSession))},
		{Says: "sends nothing to a device once SESSIONS_PER_USER ends its session",
			Rules: []string{"B33", "J16"}, Step: 10, Run: onPushWitness(onSQLiteProject(
				withPushServer(program.Settings{"SESSIONS_PER_USER": "2"}, leavesTheOldestSession),
			))},
		{Says: "tries a push no more once the session of its device ends",
			Rules: []string{"B33", "B29"}, Step: 10, Run: onPushServer(givesUpWithTheSession)},
		{Says: "forgets a device that the company does not know any more",
			Rules: []string{"B33"}, Step: 10, Run: onPushServer(forgetsAnUnknownDevice)},
		{Says: "keeps a device when the company refuses a push for another reason",
			Rules: []string{"B33"}, Step: 10, Run: onPushServer(keepsARefusedDevice)},
	}
}

// followsTheSession signs out on the phone, ends the session of the tablet from another one, then changes the password.
func followsTheSession(ctx context.Context, server pushServer, member user) error {
	phone, err := member.signInOn(ctx, "phone")
	_, tabletErr := member.openSessionNamed(ctx, "tablet")

	err = errors.Join(
		err, tabletErr, member.registerDevice(ctx, "laptop"),
		phone.send(ctx, http.MethodDelete, currentSession, "").Is(http.StatusNoContent),
		server.reachesOnly(ctx, member, "laptop", "tablet"),
	)

	shown, listErr := member.sessionsByDevice(ctx)
	err = errors.Join(
		err, listErr,
		member.send(ctx, http.MethodDelete, sessions+"/"+shown["tablet"].ID, "").Is(http.StatusNoContent),
		server.reachesOnly(ctx, member, "laptop"),
	)

	member, changeErr := member.replacePassword(ctx, replacementPassword)
	if err = errors.Join(err, changeErr); err != nil {
		return err
	}

	return errors.Join(member.registerDevice(ctx, "watch"), server.reachesOnly(ctx, member, "watch"))
}

// openSessionNamed gives the same name to the session and to the device that it registers.
func (u user) openSessionNamed(ctx context.Context, name string) (user, error) {
	opened, err := u.openSession(ctx, field("deviceName", name))
	if err != nil {
		return opened, err
	}

	return opened, opened.registerDevice(ctx, name)
}

func leavesAnExpiredSession(ctx context.Context, own project, database *databases.Database) error {
	return withPushServer(nil, func(ctx context.Context, server pushServer, member user) error {
		err := errors.Join(
			member.signsInOnEach(ctx, "phone"), server.reachesOnly(ctx, member, "phone"),
			server.expireSessions(ctx, database),
		)

		member, signInErr := member.signInOn(ctx, "tablet")
		if err = errors.Join(err, signInErr); err != nil {
			return err
		}

		return server.reachesOnly(ctx, member, "tablet")
	})(ctx, own)
}

// leavesTheOldestSession opens three sessions after the one of the member, and only two can stay.
func leavesTheOldestSession(ctx context.Context, server pushServer, member user) error {
	last, err := member.signInOn(ctx, "phone")
	err = errors.Join(err, server.reachesOnly(ctx, last, "phone"), member.signsInOnEach(ctx, "tablet"))
	last, signInErr := member.signInOn(ctx, "watch")

	if err = errors.Join(err, signInErr); err != nil {
		return err
	}

	return server.reachesOnly(ctx, last, "tablet", "watch")
}

// givesUpWithTheSession signs out between two tries of a push.
func givesUpWithTheSession(ctx context.Context, server pushServer, member user) error {
	server.companies[0].willAnswerStatuses(http.StatusServiceUnavailable).willAskToWait("4")

	phone, err := member.signInOn(ctx, "phone")
	reminder, writeErr := member.writeReminder(ctx)
	_, waitErr := server.waitForPushes(ctx, 1, reminder)

	return errors.Join(
		err, writeErr, waitErr, phone.send(ctx, http.MethodDelete, currentSession, "").Is(http.StatusNoContent),
		server.waitForNoJob(ctx), server.companies[0].receivedExactly(1),
	)
}

func forgetsAnUnknownDevice(ctx context.Context, server pushServer, member user) error {
	deviceIDs := []string{"laptop", "phone", "tablet"}

	return errors.Join(
		member.signsInOnEach(ctx, deviceIDs...), server.forgetsUnknownDevices(ctx, member, deviceIDs...),
	)
}

// forgetsUnknownDevices hears it from the status 410, then from the error `UnknownDevice` of the witness.
func (s pushServer) forgetsUnknownDevices(ctx context.Context, owner user, deviceIDs ...string) error {
	left := slices.Clone(deviceIDs)
	company := s.companies[0].willAnswerBody("{" + field("error", "unregistered") + "}")

	for _, status := range []int{http.StatusGone, http.StatusNotFound} {
		company.willAnswerStatuses(status, http.StatusOK)

		refused, err := s.deviceRefusedOnce(ctx, owner, len(left))
		if err != nil {
			return fmt.Errorf("%d: %w", status, err)
		}

		left = slices.DeleteFunc(left, func(deviceID string) bool { return deviceID == refused })
		if err = s.reachesOnly(ctx, owner, left...); err != nil {
			return fmt.Errorf("after %d for %s: %w", status, refused, err)
		}
	}

	return nil
}

// deviceRefusedOnce names the device whose push the company refuses, among as many as a new reminder should reach.
func (s pushServer) deviceRefusedOnce(ctx context.Context, owner user, expected int) (string, error) {
	reminder, err := owner.writeReminder(ctx)
	if err != nil {
		return "", err
	}

	_, waitErr := s.waitForPushes(ctx, expected, reminder)
	err = errors.Join(waitErr, sleep(ctx, quietTime))

	pushes, readErr := s.pushesOf(reminder)
	if err = errors.Join(err, readErr); err != nil {
		return "", err
	}

	refused := slices.IndexFunc(pushes, func(one sentMessage) bool { return one.status != http.StatusOK })
	if len(pushes) != expected || refused < 0 {
		return "", fmt.Errorf("the company received %d pushes, expected one for each of %d devices", len(pushes), expected)
	}

	return pushes[refused].To, s.waitForNoJob(ctx)
}

// keepsARefusedDevice answers 400, for a wrong push, then the 404 of a wrong address.
func keepsARefusedDevice(ctx context.Context, server pushServer, member user) error {
	err := member.signsInOnEach(ctx, "phone")

	for _, status := range []int{http.StatusBadRequest, http.StatusNotFound} {
		server.companies[0].willAnswerStatuses(status, http.StatusOK)

		reminder, writeErr := member.writeReminder(ctx)
		_, waitErr := server.waitForPushes(ctx, 1, reminder)

		if err = errors.Join(err, writeErr, waitErr, server.reachesOnly(ctx, member, "phone")); err != nil {
			return fmt.Errorf("after %d: %w", status, err)
		}
	}

	return nil
}
