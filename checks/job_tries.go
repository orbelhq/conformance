package checks

import (
	"context"
	"errors"
	"net/http"

	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/program"
)

const (
	// maximumTries is the first try of a job, then its 15 new ones.
	maximumTries = 16
	// triesBeforeLongDelays leave time to look at the job: its next try comes in more than ten seconds.
	triesBeforeLongDelays = 6
	// hoursOfTries is a day and a half.
	hoursOfTries = 36
)

func jobTries() []Check {
	return []Check{
		{Says: "sets a job aside after 15 new tries, until a person asks to try it again",
			Rules: []string{"F9", "F11"}, Step: 10, Run: onFailingCall(nil, setsAsideAfterTheLastTry)},
		{Says: "sets a job aside a day and a half after its first try, and not before",
			Rules: []string{"F9", "F11"}, Step: 10, Run: onFailingCall(nil, setsAnOldJobAside)},
	}
}

// failingCall is the only job of the queue. Its service always answers 409: the core tries again, and never pauses.
type failingCall struct {
	backgroundCaller

	service  *calledService
	database *databases.Database
}

func onFailingCall(
	more program.Settings, run func(context.Context, failingCall) error,
) func(context.Context, Witness) error {
	return func(ctx context.Context, witness Witness) error {
		service := startCalledService().willAnswerStatuses(http.StatusConflict)
		defer service.Close()

		settings := withPrivateHost(more, service.Listener.Addr().String())

		return onWitnessIn("background-calls", onPostgreSQLProject(
			func(ctx context.Context, own project, database *databases.Database) error {
				return own.withServer(ctx, settings, func(ctx context.Context, server projectServer) error {
					caller := backgroundCaller{projectServer: server}
					if _, err := caller.request(ctx, requestedCall{method: http.MethodPost, url: service.URL}); err != nil {
						return err
					}

					return server.whileWorkerRuns(ctx, func() error {
						return run(ctx, failingCall{caller, service, database})
					})
				})
			}))(ctx, witness)
	}
}

func setsAsideAfterTheLastTry(ctx context.Context, call failingCall) error {
	err := errors.Join(call.reachTries(ctx, maximumTries), call.service.receivedExactly(maximumTries))
	if err != nil {
		return err
	}

	return call.isSetAside(ctx)
}

// setsAnOldJobAside wants two tries one hour before the end: the failure of the first one does not set the job aside.
// One hour after the end, the core may try it once more: no rule says if it does.
func setsAnOldJobAside(ctx context.Context, call failingCall) error {
	err := call.reachTries(ctx, triesBeforeLongDelays)
	seen := len(call.service.calls())

	err = errors.Join(
		err, call.ageFirstTry(ctx, hoursOfTries-1),
		call.reachTries(ctx, seen+2),
		call.ageFirstTry(ctx, 2), call.makeNextTryDue(ctx), sleep(ctx, quietTime),
	)
	if err != nil {
		return err
	}

	return call.isSetAside(ctx)
}

// reachTries makes the next try due until the service received this number of calls. Then it lets the last one end.
func (c failingCall) reachTries(ctx context.Context, tries int) error {
	err := askUntilRight(ctx, func() error {
		return errors.Join(c.makeNextTryDue(ctx), c.service.receivedAtLeast(tries))
	})

	return errors.Join(err, sleep(ctx, quietTime))
}

func (c failingCall) makeNextTryDue(ctx context.Context) error {
	return c.runSQLFile(ctx, c.database, "ages/next-tries.sql")
}

func (c failingCall) ageFirstTry(ctx context.Context, hours int) error {
	for range hours {
		if err := c.runSQLFile(ctx, c.database, "ages/first-tries.sql"); err != nil {
			return err
		}
	}

	return nil
}

// isSetAside makes the job due again several times, which changes nothing. Then it asks for one more try.
func (c failingCall) isSetAside(ctx context.Context) error {
	const attempts = 3

	seen := len(c.service.calls())

	for range attempts {
		if err := errors.Join(c.makeNextTryDue(ctx), sleep(ctx, quietTime)); err != nil {
			return err
		}
	}

	return errors.Join(
		c.service.receivedExactly(seen), c.showsJobsOf(ctx, "SendCall"),
		c.succeeds(ctx, program.RetryJobs), c.service.waitForCalls(ctx, seen+1),
	)
}
