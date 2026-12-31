package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/orbelhq/conformance/databases"
)

func webhookTries() []Check {
	return []Check{
		{Says: "tries again a webhook that failed, with the same number, and signs the time of the new try",
			Rules: []string{"B18", "F9"}, Step: 10, Run: onPublisherWitness(map[string]http.HandlerFunc{
				"/busy": failsOnce(http.StatusServiceUnavailable, 4),
			}, triesAgainWithTheSameNumber)},
		{Says: "tries again about one second after the first failure",
			Rules: []string{"B18", "F9"}, Step: 10, Run: onPublisherWitness(map[string]http.HandlerFunc{
				"/broken": failsOnce(http.StatusInternalServerError, 0),
			}, triesAgainAfterOneSecond)},
		{Says: "waits 15 seconds for a subscriber that does not answer, and does not delay the others",
			Rules: []string{"B17", "B18", "F18"}, Step: 10, Run: givesUpAfter15Seconds},
		{Says: "stops calling a subscriber after 5 failures in a row, and not another one on the same machine",
			Rules: []string{"B24", "B17"}, Step: 10, Run: onPublisherWitness(map[string]http.HandlerFunc{
				"/broken": answersAlways(http.StatusInternalServerError),
			}, pausesOneSubscriber)},
		{Says: "stops after the answer 410, and tells the project",
			Rules: []string{"B19"}, Step: 10, Run: onPublisherWitness(map[string]http.HandlerFunc{
				"/gone": answersAlways(http.StatusGone),
			}, stopsWhenTheSubscriberIsGone)},
	}
}

func triesAgainWithTheSameNumber(ctx context.Context, publisher webhookPublisher, receiver *webhookReceiver) error {
	_, secret, err := publisher.subscribeAndReadSecret(ctx, receiver.server.URL+"/busy")
	if err = errors.Join(err, publisher.announce(ctx, "Hello").Is(http.StatusNoContent)); err != nil {
		return err
	}

	return publisher.project.whileWorkerRuns(ctx, func() error {
		received, err := receiver.waitFor(ctx, "/busy", 2)
		if err != nil {
			return err
		}

		return errors.Join(
			received[0].isTriedAgainBy(received[1]), received[0].hasTheRightTime(), received[1].hasTheRightTime(),
			received[0].isSignedWithEach(secret), received[1].isSignedWithEach(secret),
		)
	})
}

// triesAgainAfterOneSecond leaves a margin to the random part of the delay, and to the worker that looks for its work.
func triesAgainAfterOneSecond(ctx context.Context, publisher webhookPublisher, receiver *webhookReceiver) error {
	const shortest, longest = 500 * time.Millisecond, 3 * time.Second

	err := errors.Join(
		publisher.subscribeAll(ctx, receiver, "/broken"),
		publisher.announce(ctx, "Hello").Is(http.StatusNoContent),
	)
	if err != nil {
		return err
	}

	return publisher.project.whileWorkerRuns(ctx, func() error {
		received, err := receiver.waitFor(ctx, "/broken", 2)
		if err != nil {
			return err
		}

		if waited := received[1].at.Sub(received[0].at); waited < shortest || waited > longest {
			return fmt.Errorf("the second try came after %s, expected about one second", waited)
		}

		return nil
	})
}

// isTriedAgainBy a second webhook, not before the 4 seconds that the subscriber asked for.
func (d delivery) isTriedAgainBy(second delivery) error {
	if d.id == "" || d.id != second.id || d.body != second.body {
		return fmt.Errorf("the second try has another number or another body: %q then %q", d.id, second.id)
	}

	if waited := second.at.Sub(d.at); waited < 4*time.Second {
		return fmt.Errorf("the second try came after %s, and the subscriber asked for 4 seconds", waited)
	}

	return nil
}

// hasTheRightTime when the time that is signed is the one of this try.
func (d delivery) hasTheRightTime() error {
	seconds, err := strconv.ParseInt(d.timestamp, 10, 64)
	if err != nil {
		return err
	}

	if late := d.at.Sub(time.Unix(seconds, 0)); late < -time.Second || late > 3*time.Second {
		return fmt.Errorf("a webhook arrived %s after the time that it gives", late)
	}

	return nil
}

// staysSilent gives the time that the first caller waited.
func staysSilent(waited chan<- time.Duration) http.HandlerFunc {
	return func(_ http.ResponseWriter, request *http.Request) {
		started := time.Now()

		<-request.Context().Done()

		select {
		case waited <- time.Since(started):
		default:
		}
	}
}

// givesUpAfter15Seconds needs a worker with several places: with SQLite, it has only one.
func givesUpAfter15Seconds(ctx context.Context, witness Witness) error {
	waited := make(chan time.Duration, 1)
	send := onPublisherWithReceiver(map[string]http.HandlerFunc{"/silent": staysSilent(waited)},
		func(ctx context.Context, publisher webhookPublisher, receiver *webhookReceiver) error {
			err := errors.Join(
				publisher.subscribeAll(ctx, receiver, "/before", "/silent", "/after"),
				publisher.announce(ctx, "Hello").Is(http.StatusNoContent),
			)
			if err != nil {
				return err
			}

			return publisher.project.whileWorkerRuns(ctx, func() error {
				if err := receiver.receivesOneOnEach(ctx, "/before", "/silent", "/after"); err != nil {
					return err
				}

				if len(waited) != 0 {
					return errors.New("the silent subscriber delayed another one")
				}

				return endsAfter15Seconds(waited)
			})
		})

	return onOrderWitness(onPostgreSQLProject(func(ctx context.Context, own project, _ *databases.Database) error {
		return send(ctx, own)
	}))(ctx, witness)
}

func (r *webhookReceiver) receivesOneOnEach(ctx context.Context, paths ...string) error {
	for _, path := range paths {
		if _, err := r.waitFor(ctx, path, 1); err != nil {
			return err
		}
	}

	return nil
}

func endsAfter15Seconds(waited <-chan time.Duration) error {
	select {
	case duration := <-waited:
		if duration < 13*time.Second || duration > 18*time.Second {
			return fmt.Errorf("the call ended after %s, expected 15 seconds", duration)
		}

		return nil
	case <-time.After(time.Minute):
		return errors.New("the call did not end")
	}
}

func stopsWhenTheSubscriberIsGone(ctx context.Context, publisher webhookPublisher, receiver *webhookReceiver) error {
	subscriber, err := publisher.subscribe(ctx, receiver.server.URL+"/gone")
	if err != nil {
		return err
	}

	if err := publisher.announce(ctx, "Hello").Is(http.StatusNoContent); err != nil {
		return err
	}

	return publisher.project.whileWorkerRuns(ctx, func() error {
		stopped := askUntilRight(ctx, func() error { return publisher.isNoLongerActive(ctx, subscriber) })

		time.Sleep(quietTime)

		return errors.Join(stopped, receiver.hasReceived("/gone", 1))
	})
}

// pausesOneSubscriber runs on SQLite, where the worker does one thing at a time: no call leaves during the fifth one.
func pausesOneSubscriber(ctx context.Context, publisher webhookPublisher, receiver *webhookReceiver) error {
	failures := []error{publisher.subscribeAll(ctx, receiver, "/broken")}
	for range 4 * failuresBeforePause {
		failures = append(failures, publisher.announce(ctx, "Hello").Is(http.StatusNoContent))
	}

	if err := errors.Join(failures...); err != nil {
		return err
	}

	return publisher.project.whileWorkerRuns(ctx, func() error {
		tries, err := receiver.waitFor(ctx, "/broken", failuresBeforePause)
		if err != nil {
			return err
		}

		sent := errors.Join(
			publisher.subscribeAll(ctx, receiver, "/healthy"), publisher.announce(ctx, "Hello").Is(http.StatusNoContent),
		)
		arrived := askWithin(ctx, callPause/3, func() error { return receiver.hasReceived("/healthy", 1) })

		almostTheEnd := time.Until(tries[failuresBeforePause-1].at.Add(callPause - 5*time.Second))

		return errors.Join(sent, arrived, sleep(ctx, almostTheEnd), receiver.hasReceived("/broken", failuresBeforePause))
	})
}
