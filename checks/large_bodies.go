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
	// longestTurnWait is how long a large body waits for its turn before the refusal.
	longestTurnWait = 3 * time.Second
)

// largeBodies need their own server: the ones of another check would take the same turns.
func largeBodies() []Check {
	return []Check{
		{Says: "treats eight large bodies at once, refuses the next one after 3 seconds, and still answers the others",
			Rules: []string{"M3"}, Step: 6, Run: onNewSQLiteServer(nil, refusesALargeBodyThatWaitsTooLong)},
		{Says: "treats a large body that waited for its turn less than 3 seconds",
			Rules: []string{"M3"}, Step: 6, Run: onNewSQLiteServer(nil, treatsALargeBodyAfterItsTurn)},
	}
}

func refusesALargeBodyThatWaitsTooLong(ctx context.Context, server *program.Server) error {
	client := api.Client{Address: server.Address}
	busy := sendLargeBodies(ctx, client, 6)

	small := finishesWithin(time.Second, func() error {
		return sendPause(ctx, client, 0, largestUsualBody).Is(http.StatusNoContent)
	})

	asked := time.Now()
	refused := isBusy(sendLargeBody(ctx, client, 0))

	if waited := time.Since(asked); waited < longestTurnWait-time.Second/2 || waited > longestTurnWait+2*time.Second {
		refused = errors.Join(refused, fmt.Errorf("the refusal came after %s, expected %s", waited, longestTurnWait))
	}

	return errors.Join(
		small, refused, areAllAccepted(<-busy), sendLargeBody(ctx, client, 0).Is(http.StatusNoContent),
	)
}

func treatsALargeBodyAfterItsTurn(ctx context.Context, server *program.Server) error {
	client := api.Client{Address: server.Address}
	busy := sendLargeBodies(ctx, client, 2)

	asked := time.Now()
	last := sendLargeBody(ctx, client, 0).Is(http.StatusNoContent)

	if waited := time.Since(asked); waited < time.Second/2 {
		last = errors.Join(last, fmt.Errorf("the ninth large body was treated beside the others, after %s", waited))
	}

	return errors.Join(last, areAllAccepted(<-busy))
}

// sendLargeBodies asks for every turn, for these seconds. After one second, all of them are taken.
func sendLargeBodies(ctx context.Context, client api.Client, seconds int) <-chan []api.Answer {
	answers := make(chan []api.Answer, 1)

	go func() {
		answers <- atOnce(largeBodiesAtOnce, func() api.Answer { return sendLargeBody(ctx, client, seconds) })
	}()

	time.Sleep(time.Second)

	return answers
}

func sendLargeBody(ctx context.Context, client api.Client, seconds int) api.Answer {
	return sendPause(ctx, client, seconds, largestUsualBody+1)
}

func sendPause(ctx context.Context, client api.Client, seconds, size int) api.Answer {
	return client.Post(ctx, sentPauses, padded(fmt.Sprintf(`{"seconds":%d}`, seconds), size))
}

func areAllAccepted(answers []api.Answer) error {
	var failures []error

	for _, answer := range answers {
		failures = append(failures, answer.Is(http.StatusNoContent))
	}

	return errors.Join(failures...)
}
