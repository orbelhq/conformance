package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync/atomic"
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
		{Says: "treats four large bodies at once from one user, whatever the address",
			Rules: []string{"M3"}, Step: 6, Run: onAccountServer(behindAProxy, withMember(keepsTurnsForOtherUsers))},
	}
}

// pauseSender sends large bodies from an address, with the token of a user when there is one.
type pauseSender struct {
	addressedCaller

	token string
}

// senderAt gives a sender for each number: its address is in a range that is kept for the tests of networks.
func senderAt(server *program.Server, number int) pauseSender {
	address := fmt.Sprintf("198.18.%d.%d", number/256, number%256)

	return pauseSender{addressedCaller: addressedCaller{api.Client{Address: server.Address}, address}}
}

func refusesALargeBodyThatWaitsTooLong(ctx context.Context, server *program.Server) error {
	busy := takeEveryTurn(ctx, server, 6)
	next := senderAt(server, 3)

	small := finishesWithin(time.Second, func() error {
		return next.sendPause(ctx, 0, largestUsualBody).Is(http.StatusNoContent)
	})

	asked := time.Now()
	refused := isBusy(next.sendLargeBody(ctx, 0))

	if waited := time.Since(asked); waited < longestTurnWait-time.Second/2 || waited > longestTurnWait+2*time.Second {
		refused = errors.Join(refused, fmt.Errorf("the refusal came after %s, expected %s", waited, longestTurnWait))
	}

	return errors.Join(
		small, refused, areAllAccepted(<-busy), next.sendLargeBody(ctx, 0).Is(http.StatusNoContent),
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
	busy := sendLargeBodies(ctx, 6, senderAt(server, 1))

	return errors.Join(senderAt(server, 2).isTreatedAtOnce(ctx), treatsFourAndRefusesTheOthers(<-busy))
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

	return errors.Join(other.isTreatedAtOnce(ctx), treatsFourAndRefusesTheOthers(<-busy))
}

func (s pauseSender) isTreatedAtOnce(ctx context.Context) error {
	return finishesWithin(time.Second, func() error {
		return s.sendLargeBody(ctx, 0).Is(http.StatusNoContent)
	})
}

func treatsFourAndRefusesTheOthers(answers []api.Answer) error {
	treated, err := countOf(answers, http.StatusNoContent, http.StatusServiceUnavailable)
	if treated != largeBodiesOfACaller {
		err = errors.Join(err, fmt.Errorf(
			"%d large bodies of one caller were treated at once, expected %d", treated, largeBodiesOfACaller,
		))
	}

	return err
}

// takeEveryTurn sends eight large bodies from two addresses, for these seconds.
func takeEveryTurn(ctx context.Context, server *program.Server, seconds int) <-chan []api.Answer {
	return sendLargeBodies(ctx, seconds, senderAt(server, 1), senderAt(server, 2))
}

// sendLargeBodies asks for eight turns, and shares them between the senders. After one second, they took those that
// they can have.
func sendLargeBodies(ctx context.Context, seconds int, senders ...pauseSender) <-chan []api.Answer {
	answers := make(chan []api.Answer, 1)

	var sent atomic.Int64

	go func() {
		answers <- atOnce(largeBodiesAtOnce, func() api.Answer {
			return senders[int(sent.Add(1))%len(senders)].sendLargeBody(ctx, seconds)
		})
	}()

	time.Sleep(time.Second)

	return answers
}

func (s pauseSender) sendLargeBody(ctx context.Context, seconds int) api.Answer {
	return s.sendPause(ctx, seconds, largestUsualBody+1)
}

func (s pauseSender) sendPause(ctx context.Context, seconds, size int) api.Answer {
	return s.sendBody(ctx, padded(fmt.Sprintf(`{"seconds":%d}`, seconds), size))
}

func (s pauseSender) sendBody(ctx context.Context, body string) api.Answer {
	request := api.Request{Method: http.MethodPost, Path: sentPauses, Body: body}

	if s.token != "" {
		request.Headers = map[string]string{"Authorization": "Bearer " + s.token}
	}

	return s.send(ctx, request)
}

func areAllAccepted(answers []api.Answer) error {
	var failures []error

	for _, answer := range answers {
		failures = append(failures, answer.Is(http.StatusNoContent))
	}

	return errors.Join(failures...)
}
