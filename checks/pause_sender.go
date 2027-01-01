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

func (s pauseSender) isTreatedAtOnce(ctx context.Context) error {
	return finishesWithin(time.Second, func() error {
		return s.sendLargeBody(ctx, 0).Is(http.StatusNoContent)
	})
}

func (s pauseSender) isRefusedAfterItsWait(ctx context.Context) error {
	asked := time.Now()
	refused := isBusy(s.sendLargeBody(ctx, 0))

	if waited := time.Since(asked); waited < longestTurnWait-time.Second/2 || waited > longestTurnWait+2*time.Second {
		refused = errors.Join(refused, fmt.Errorf("the refusal came after %s, expected %s", waited, longestTurnWait))
	}

	return refused
}
