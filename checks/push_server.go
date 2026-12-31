package checks

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

const (
	devices   = "/v1/devices"
	reminders = "/v1/reminders"

	reminderNotification = "ReminderNotification"
)

// pushServer is a running server of the witness `push`, or of a project in its folder. Its worker runs.
type pushServer struct {
	accountServer

	worker *program.Server
	// companies carry the pushes, in the order in which the witness names them.
	companies []*calledService
}

func onPushWitness(run func(context.Context, Witness) error) func(context.Context, Witness) error {
	return onWitnessIn("push", run)
}

// onPushServer gives a check its own server with one company of pushes, on a new SQLite file, and a signed in user.
func onPushServer(run func(context.Context, pushServer, user) error) func(context.Context, Witness) error {
	return onPushWitness(onSQLiteProject(withPushServer(nil, run)))
}

func withPushServer(
	settings program.Settings, run func(context.Context, pushServer, user) error,
) func(context.Context, project) error {
	return withPushServerWithoutMember(settings, func(ctx context.Context, server pushServer) error {
		return withMember(func(ctx context.Context, _ accountServer, member user) error {
			return run(ctx, server, member)
		})(ctx, server.accountServer)
	})
}

// withPushServerWithoutMember creates no user.
func withPushServerWithoutMember(
	settings program.Settings, run func(context.Context, pushServer) error,
) func(context.Context, project) error {
	return func(ctx context.Context, own project) error {
		services, hosts := startCalledServices(2)
		defer closeAll(services)

		all := pushSettings(hosts)
		maps.Copy(all, settings)

		return withAccountServer(all, func(ctx context.Context, server accountServer) error {
			return server.whileRuns(ctx, program.Work, func(worker *program.Server) error {
				return run(ctx, pushServer{server, worker, services})
			})
		})(ctx, own)
	}
}

// pushSettings gives an address to each company, in the order in which the witness names them.
func pushSettings(hosts []string) program.Settings {
	settings := privateHosts(hosts...)
	settings["ALPHA_PUSH_URL"] = "http://" + hosts[0]
	settings["BETA_PUSH_URL"] = "http://" + hosts[1]

	return settings
}

func (u user) sendDevice(ctx context.Context, body string) api.Answer {
	return u.send(ctx, http.MethodPost, devices, "{"+body+"}")
}

func (u user) registerDevice(ctx context.Context, deviceID string) error {
	return u.sendDevice(ctx, field("deviceId", deviceID)).Is(http.StatusNoContent)
}

// signInOn opens one more session of this user, and registers this device in it.
func (u user) signInOn(ctx context.Context, deviceID string) (user, error) {
	signedIn, err := u.openSession(ctx)
	if err != nil {
		return signedIn, err
	}

	return signedIn, signedIn.registerDevice(ctx, deviceID)
}

func (u user) signsInOnEach(ctx context.Context, deviceIDs ...string) error {
	for _, deviceID := range deviceIDs {
		if _, err := u.signInOn(ctx, deviceID); err != nil {
			return err
		}
	}

	return nil
}

// writeReminder gives the identifier of a reminder, which leaves by push for this user.
func (u user) writeReminder(ctx context.Context) (string, error) {
	var reminder struct {
		ID string `json:"id"`
	}

	err := u.send(ctx, http.MethodPost, reminders, "").Read(http.StatusCreated, &reminder)

	return reminder.ID, err
}

func reminderText(reminder string) string { return "Reminder " + reminder + " is waiting." }

// pushesOf gives every try of a reminder, in the order in which they came.
func (s pushServer) pushesOf(reminder string) ([]sentMessage, error) {
	return messagesThat(s.companies, func(one sentMessage) bool { return one.Text == reminderText(reminder) })
}

func (s pushServer) waitForPushes(ctx context.Context, count int, reminder string) ([]sentMessage, error) {
	return waitForMessages(ctx, count, func() ([]sentMessage, error) { return s.pushesOf(reminder) })
}

// reachesOnly writes a reminder for this user, and wants one push on each of these devices, and none elsewhere.
func (s pushServer) reachesOnly(ctx context.Context, owner user, deviceIDs ...string) error {
	reminder, err := owner.writeReminder(ctx)
	if err != nil {
		return err
	}

	_, err = s.waitForPushes(ctx, len(deviceIDs), reminder)
	err = errors.Join(err, sleep(ctx, quietTime))

	pushes, readErr := s.pushesOf(reminder)
	if err = errors.Join(err, readErr); err != nil {
		return err
	}

	return wentToEach(pushes, deviceIDs)
}

func wentToEach(pushes []sentMessage, deviceIDs []string) error {
	reached := make([]string, len(pushes))
	for place, push := range pushes {
		reached[place] = push.To
	}

	slices.Sort(reached)

	if expected := slices.Sorted(slices.Values(deviceIDs)); !slices.Equal(reached, expected) {
		return fmt.Errorf("the pushes went to %q, expected %q", reached, expected)
	}

	return nil
}
