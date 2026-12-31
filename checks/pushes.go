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

func pushChecks() []Check {
	return slices.Concat(pushes(), registeredDevices(), forgottenDevices(), pushCompanies(), unknownCompanies())
}

func pushes() []Check {
	return []Check{
		{Says: "sends a push to each device of its user, and to no device of another user",
			Rules: []string{"B32", "B33"}, Step: 10, Run: onPushServer(sendsAPushToEachDevice)},
		{Says: "sends a push to the other devices when one fails, then tries only those that failed",
			Rules: []string{"B32"}, Step: 10, Run: onPushServer(triesOnlyTheFailedDeviceAgain)},
		{Says: "skips a push to a user without a device",
			Rules: []string{"B30", "B33"}, Step: 10, Run: onPushServer(skipsAUserWithoutADevice)},
		{Says: "keeps no device and no text of a push in the jobs",
			Rules: []string{"B29"}, Step: 10, Run: onPushWitness(onPostgreSQLProject(keepsNoDeviceInTheJobs))},
		{Says: "writes no device and no text of a push in the logs",
			Rules: []string{"B29"}, Step: 10, Run: onPushWitness(onSQLiteProject(
				withPushServer(program.Settings{"LOG_LEVEL": "debug"}, hidesTheDevices),
			))},
	}
}

func sendsAPushToEachDevice(ctx context.Context, server pushServer, member user) error {
	teammate, err := server.createSignedInUser(ctx, teammateEmail, program.CreateTeammate)
	if err = errors.Join(err, teammate.registerDevice(ctx, "teammate-phone")); err != nil {
		return err
	}

	err = errors.Join(
		member.signsInOnEach(ctx, "phone", "tablet"), server.reachesOnly(ctx, member, "phone", "tablet"),
		server.reachesOnly(ctx, teammate, "teammate-phone"),
	)

	for _, call := range server.companies[0].calls() {
		if call.key() == "" {
			err = errors.Join(err, errors.New("a push has no Idempotency-Key"))
		}
	}

	return errors.Join(err, server.titlesEachPush())
}

func (s pushServer) titlesEachPush() error {
	sent, err := messagesOf(0, s.companies[0])

	for _, push := range sent {
		if push.Title != "Reminder" {
			err = errors.Join(err, fmt.Errorf("a push has the title %q, expected the one of the notification", push.Title))
		}
	}

	return err
}

// triesOnlyTheFailedDeviceAgain refuses the first push and the third one, whatever their devices are.
func triesOnlyTheFailedDeviceAgain(ctx context.Context, server pushServer, member user) error {
	server.companies[0].willAnswerStatuses(
		http.StatusInternalServerError, http.StatusOK, http.StatusInternalServerError, http.StatusOK,
	)

	err := member.signsInOnEach(ctx, "phone", "tablet", "laptop")
	reminder, writeErr := member.writeReminder(ctx)
	_, waitErr := server.waitForPushes(ctx, 5, reminder)
	err = errors.Join(err, writeErr, waitErr, sleep(ctx, quietTime))

	tries, readErr := server.pushesOf(reminder)
	if err = errors.Join(err, readErr); err != nil {
		return err
	}

	expected := []string{"phone", "tablet", "laptop"}

	for _, try := range tries[:3] {
		if try.status != http.StatusOK {
			expected = append(expected, try.To)
		}
	}

	return errors.Join(
		wentToEach(tries, expected), wentToEach(tries[:3], expected[:3]), haveOneKeyForEachDevice(tries),
		server.waitForNoJob(ctx),
	)
}

// haveOneKeyForEachDevice compares the Idempotency-Key of these pushes. For the company, a push with a known key is one
// that it already sent.
func haveOneKeyForEachDevice(tries []sentMessage) error {
	devicesByKey, keysByDevice := map[string]string{}, map[string]string{}

	for _, try := range tries {
		if knownDevice, isKnown := devicesByKey[try.key]; isKnown && knownDevice != try.To {
			return fmt.Errorf("the Idempotency-Key %q is for %s, then for %s", try.key, knownDevice, try.To)
		}

		if knownKey, isKnown := keysByDevice[try.To]; isKnown && knownKey != try.key {
			return fmt.Errorf("the Idempotency-Key for %s is %q, then %q", try.To, knownKey, try.key)
		}

		devicesByKey[try.key], keysByDevice[try.To] = try.To, try.key
	}

	return nil
}

func (s pushServer) waitForNoJob(ctx context.Context) error {
	return askUntilRight(ctx, func() error { return s.showsNoJobOf(ctx, reminderNotification) })
}

func skipsAUserWithoutADevice(ctx context.Context, server pushServer, member user) error {
	_, err := member.writeReminder(ctx)

	return errors.Join(
		err, waitForLines(ctx, server.worker, eventLines{"notification.skipped", "info", 1}), sleep(ctx, quietTime),
		server.companies[0].receivedExactly(0), server.waitForNoJob(ctx),
	)
}

// hidesTheDevices makes the company repeat the push in its first refusal, as some do. The core also refuses a request.
func hidesTheDevices(ctx context.Context, server pushServer, member user) error {
	const secret = "secret-of-the-phone"

	server.companies[0].willAnswerStatuses(http.StatusInternalServerError, http.StatusOK).
		willAnswerBody("{" + field("error", secret+" refused: Your reminder is waiting.") + "}")

	err := errors.Join(
		member.sendDevice(ctx, field("deviceId", secret)+","+field("unknown", secret)).Blames("unknown: unknown_field"),
		member.signsInOnEach(ctx, secret),
	)
	reminder, writeErr := member.writeReminder(ctx)
	_, waitErr := server.waitForPushes(ctx, 2, reminder)

	return errors.Join(
		err, writeErr, waitErr, waitForLines(ctx, server.worker, eventLines{"notification.sent", "info", 1}),
		hidesEach("the logs of the server", server.process.Output.Text(), secret),
		hidesEach("the logs of the worker", server.worker.Output.Text(), secret, "is waiting."),
	)
}

// keepsNoDeviceInTheJobs reads the table while the job must know which device already received its push.
func keepsNoDeviceInTheJobs(ctx context.Context, own project, database *databases.Database) error {
	return withPushServer(nil, func(ctx context.Context, server pushServer, member user) error {
		server.companies[0].willAnswerStatuses(http.StatusOK, http.StatusInternalServerError)

		err := member.signsInOnEach(ctx, "secret-of-the-phone", "secret-of-the-tablet")
		reminder, writeErr := member.writeReminder(ctx)
		_, waitErr := server.waitForPushes(ctx, 3, reminder)
		jobs, readErr := jobsIn(ctx, database)

		if err = errors.Join(err, writeErr, waitErr, readErr); err != nil {
			return err
		}

		return hidesEach("the table of the jobs", jobs, "secret-of-the-phone", "secret-of-the-tablet", "is waiting.")
	})(ctx, own)
}
