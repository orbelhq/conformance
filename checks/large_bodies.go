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

const (
	sentPauses = "/v1/pauses"
	// largestUsualBody is 64 KB: a body with one byte more is a large one.
	largestUsualBody = 64 << 10
	// largeBodiesAtOnce is how many bodies of more than 64 KB a program treats at the same time.
	largeBodiesAtOnce = 8
	// largeBodiesOfACaller is how many of them may come from one user, or from one address without a user.
	largeBodiesOfACaller = 4
	// longestTurnWait is how long a large body waits for its turn before the refusal.
	longestTurnWait = 3 * time.Second
)

// largeBodies need their own server: the ones of another check would take the same turns.
func largeBodies() []Check {
	behindAProxy := program.Settings{"TRUSTED_PROXIES": "127.0.0.1"}

	return []Check{
		{Says: "treats eight large bodies at once, refuses the next one after 3 seconds, and still answers the others",
			Rules: []string{"M3"}, Step: 6, Run: onNewSQLiteServer(behindAProxy, refusesALargeBodyThatWaitsTooLong)},
		{Says: "treats a large body that waited for its turn less than 3 seconds",
			Rules: []string{"M3"}, Step: 6, Run: onNewSQLiteServer(behindAProxy, treatsALargeBodyAfterItsTurn)},
		{Says: "treats four large bodies at once from one address, and keeps the other turns for the others",
			Rules: []string{"M3"}, Step: 6, Run: onNewSQLiteServer(behindAProxy, keepsTurnsForOtherAddresses)},
		{Says: "treats the next large bodies of one address after their turn",
			Rules: []string{"M3"}, Step: 6, Run: onNewSQLiteServer(behindAProxy, treatsTheNextBodiesOfAnAddress)},
		{Says: "treats four large bodies at once from one user, whatever the address",
			Rules: []string{"M3"}, Step: 6, Run: onAccountServer(behindAProxy, withMember(keepsTurnsForOtherUsers))},
	}
}

func refusesALargeBodyThatWaitsTooLong(ctx context.Context, server *program.Server) error {
	busy := takeEveryTurn(ctx, server, 6)
	next := senderAt(server, 3)

	small := finishesWithin(time.Second, func() error {
		return next.sendPause(ctx, 0, largestUsualBody).Is(http.StatusNoContent)
	})

	return errors.Join(
		small,
		next.isRefusedAfterItsWait(ctx),
		areAllAccepted(<-busy),
		next.sendLargeBody(ctx, 0).Is(http.StatusNoContent),
	)
}

func treatsALargeBodyAfterItsTurn(ctx context.Context, server *program.Server) error {
	busy := takeEveryTurn(ctx, server, 2)

	asked := time.Now()
	last := senderAt(server, 3).sendLargeBody(ctx, 0).Is(http.StatusNoContent)

	if waited := time.Since(asked); waited < time.Second/2 {
		last = errors.Join(last, fmt.Errorf("the ninth large body was treated beside the others, after %s", waited))
	}

	return errors.Join(last, areAllAccepted(<-busy))
}

func keepsTurnsForOtherAddresses(ctx context.Context, server *program.Server) error {
	sender := senderAt(server, 1)
	busy := sendLargeBodies(ctx, 6, sender)

	return errors.Join(
		senderAt(server, 2).isTreatedAtOnce(ctx),
		sender.isRefusedAfterItsWait(ctx),
		treatsFourAndRefusesTheOthers(<-busy),
	)
}

// treatsTheNextBodiesOfAnAddress sends eight bodies: the last four wait as long as the first four last.
func treatsTheNextBodiesOfAnAddress(ctx context.Context, server *program.Server) error {
	const seconds = 2

	asked := time.Now()
	err := areAllAccepted(<-sendLargeBodies(ctx, seconds, senderAt(server, 1)))

	if spent := time.Since(asked); spent < 2*seconds*time.Second {
		err = errors.Join(err, fmt.Errorf("eight large bodies of one address were treated together, in %s", spent))
	}

	return err
}

// keepsTurnsForOtherUsers changes the address at each body: only the user is the same. The other user has the address
// of one of these bodies.
func keepsTurnsForOtherUsers(ctx context.Context, server accountServer, member user) error {
	admin, err := server.createSignedInUser(ctx, adminEmail, program.CreateAdmin)
	if err != nil {
		return err
	}

	var senders []pauseSender

	for number := range largeBodiesAtOnce {
		sender := senderAt(server.process, number)
		sender.token = member.token
		senders = append(senders, sender)
	}

	other := senders[0]
	other.token = admin.token

	busy := sendLargeBodies(ctx, 6, senders...)

	return errors.Join(
		other.isTreatedAtOnce(ctx),
		senders[1].isRefusedAfterItsWait(ctx),
		treatsFourAndRefusesTheOthers(<-busy),
	)
}

func treatsFourAndRefusesTheOthers(answers []api.Answer) error {
	err := haveStatusOrAreBusy(answers, http.StatusNoContent, largeBodiesOfACaller)

	treated, countErr := countOf(answers, http.StatusNoContent, http.StatusServiceUnavailable)
	if treated > largeBodiesOfACaller {
		err = errors.Join(err, fmt.Errorf("%d large bodies of one caller were treated at once", treated))
	}

	return errors.Join(err, countErr)
}

// takeEveryTurn sends eight large bodies from two addresses, for these seconds.
func takeEveryTurn(ctx context.Context, server *program.Server, seconds int) <-chan []api.Answer {
	return sendLargeBodies(ctx, seconds, senderAt(server, 1), senderAt(server, 2))
}

// sendLargeBodies asks for eight turns, and shares them between the senders. After one second, they took those that
// they can have.
func sendLargeBodies(ctx context.Context, seconds int, senders ...pauseSender) <-chan []api.Answer {
	answers := make(chan []api.Answer, 1)

	go func() {
		answers <- eachAtOnce(largeBodiesAtOnce, func(number int) api.Answer {
			return senders[number%len(senders)].sendLargeBody(ctx, seconds)
		})
	}()

	time.Sleep(time.Second)

	return answers
}

func areAllAccepted(answers []api.Answer) error {
	var failures []error

	for _, answer := range answers {
		failures = append(failures, answer.Is(http.StatusNoContent))
	}

	return errors.Join(failures...)
}
