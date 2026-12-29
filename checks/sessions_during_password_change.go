package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

func sessionsDuringPasswordChange() []Check {
	return onEachDatabaseWithAccounts(
		Check{Says: "ends a session that opens while the password changes", Rules: []string{"J17", "D6"}, Step: 6},
		withAccountServer(program.Settings{"TRUSTED_PROXIES": "127.0.0.1"}, withMember(endsSessionsOpenedMeanwhile)),
	)
}

// endsSessionsOpenedMeanwhile changes the password several times, each time a little later among the sign ins: only a
// sign in that reads the old password before the change, and opens its session after, shows a core that forgets it.
func endsSessionsOpenedMeanwhile(ctx context.Context, _ accountServer, member user) error {
	const changes = 6

	start := time.Now()

	member, err := member.replacePassword(ctx, replacementPassword)
	if err != nil {
		return err
	}

	// The sign ins last twice as long as a change that is alone.
	pause := 2 * time.Since(start) / signInsDuringChange
	next := program.UserPassword
	opened := 0

	for number := range changes {
		during, err := member.signInDuringChange(ctx, passwordChange{
			next:    next,
			delay:   time.Duration(number) * pause / changes,
			address: fmt.Sprintf("203.0.113.%d", number+1),
			pause:   pause,
		})
		if err != nil {
			return err
		}

		opened += during
		member.password, next = next, member.password

		member, err = member.openSession(ctx)
		if err != nil {
			return err
		}
	}

	if opened == 0 {
		return fmt.Errorf("no session opened during %d changes of the password: this proves nothing", changes)
	}

	return nil
}

const signInsDuringChange = signInsPerEmailAndAddress - 1

// passwordChange is sent after this delay, while this address signs in with the old password, once per pause.
type passwordChange struct {
	next    string
	delay   time.Duration
	address string
	pause   time.Duration
}

// signInDuringChange gives how many sessions opened with the old password, and an error when one of them still works.
func (u user) signInDuringChange(ctx context.Context, change passwordChange) (int, error) {
	changed := make(chan api.Answer, 1)
	delays := make(chan time.Duration, signInsDuringChange)

	for number := range signInsDuringChange {
		delays <- time.Duration(number) * change.pause
	}

	go func() {
		time.Sleep(change.delay)

		changed <- u.changePasswordWhenFree(ctx, change.next)
	}()

	answers := atOnce(signInsDuringChange, func() api.Answer {
		time.Sleep(<-delays)

		return u.signInFrom(ctx, change.address)
	})

	opened, err := countOf(answers, http.StatusCreated, http.StatusUnauthorized, http.StatusServiceUnavailable)
	failures := []error{err, (<-changed).Is(http.StatusNoContent)}

	for _, answer := range answers {
		if answer.Is(http.StatusCreated) == nil {
			session, err := u.withTokenOf(answer)
			failures = append(failures, err, session.isSignedOut(ctx))
		}
	}

	return opened, errors.Join(failures...)
}

// changePasswordWhenFree asks again after a 503: a core can answer it while the sign ins hold the database.
func (u user) changePasswordWhenFree(ctx context.Context, next string) api.Answer {
	const tries = 5

	answer := u.changePassword(ctx, next)
	for range tries - 1 {
		if answer.Is(http.StatusServiceUnavailable) != nil {
			break
		}

		answer = u.changePassword(ctx, next)
	}

	return answer
}
