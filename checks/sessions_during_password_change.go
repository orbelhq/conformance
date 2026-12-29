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
// session that is stored at the very moment of the change shows a core that does not lock the account.
func endsSessionsOpenedMeanwhile(ctx context.Context, _ accountServer, member user) error {
	const changes = 5

	next := replacementPassword
	opened := 0

	for number := range changes {
		during, err := member.signInDuringChange(ctx, passwordChange{
			next:    next,
			delay:   time.Duration(number) * signInPause,
			address: fmt.Sprintf("203.0.113.%d", number+1),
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

// signInPause is the time between two sign ins around a change of the password.
const signInPause = 12 * time.Millisecond

// passwordChange is sent after this delay, while this address signs in with the old password.
type passwordChange struct {
	next    string
	delay   time.Duration
	address string
}

// signInDuringChange gives how many sessions opened with the old password, and an error when one of them still works.
func (u user) signInDuringChange(ctx context.Context, change passwordChange) (int, error) {
	const signIns = signInsPerEmailAndAddress - 1

	changed := make(chan api.Answer, 1)
	delays := make(chan time.Duration, signIns)

	for number := range signIns {
		delays <- time.Duration(number) * signInPause
	}

	go func() {
		time.Sleep(change.delay)

		changed <- u.changePassword(ctx, change.next)
	}()

	answers := atOnce(signIns, func() api.Answer {
		time.Sleep(<-delays)

		return u.signInFrom(ctx, change.address)
	})

	opened, err := countOf(answers, http.StatusCreated, http.StatusUnauthorized)
	failures := []error{err, (<-changed).Is(http.StatusNoContent)}

	for _, answer := range answers {
		if answer.Is(http.StatusCreated) == nil {
			session, err := u.withTokenOf(answer)
			failures = append(failures, err, session.isSignedOut(ctx))
		}
	}

	return opened, errors.Join(failures...)
}
