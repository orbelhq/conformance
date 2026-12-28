package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/orbelhq/conformance/api"
)

// slack is what a busy machine may add to a limit.
const slack = 4 * time.Second

func times() []Check {
	return []Check{
		{Says: "cuts a caller that sends its headers for more than 5 seconds", Rules: []string{"P5"}, Step: 3, Run: cutsSlowHeaders},
		{Says: "cuts a caller that sends its body for more than 15 seconds", Rules: []string{"P5"}, Step: 3, Run: cutsASlowBody},
		{Says: "ends an answer that takes more than 30 seconds", Rules: []string{"P5"}, Step: 3, Run: endsASlowAnswer},
		{Says: "lets one address take more time", Rules: []string{"P22"}, Step: 3, Run: letsAnAddressTakeMoreTime},
	}
}

func cutsSlowHeaders(ctx context.Context, bench Bench) error {
	drip := api.Drip{Start: "GET " + countries + "FR HTTP/1.1\r\nHost: witness\r\n", Piece: "X-Slow: 1\r\n"}

	return cutsAfter(ctx, bench, drip, 5*time.Second)
}

func cutsASlowBody(ctx context.Context, bench Bench) error {
	head := "POST " + visits + " HTTP/1.1\r\nHost: witness\r\nContent-Type: application/json\r\nContent-Length: 1000\r\n\r\n{"

	return cutsAfter(ctx, bench, api.Drip{Start: head, Piece: " "}, 15*time.Second)
}

func cutsAfter(ctx context.Context, bench Bench, drip api.Drip, limit time.Duration) error {
	waited, err := bench.API().Hold(ctx, drip, limit+slack)
	if err != nil {
		return err
	}

	if waited < limit-time.Second {
		return fmt.Errorf("the server left after %s, expected %s", waited, limit)
	}

	return nil
}

func endsASlowAnswer(ctx context.Context, bench Bench) error {
	limited, cancel := context.WithTimeout(ctx, 30*time.Second+slack)
	defer cancel()

	answer := bench.API().Get(limited, pauses+"45")
	if errors.Is(answer.Failure(), context.DeadlineExceeded) {
		return errors.New("no end after 30 seconds")
	}

	if answer.Failure() == nil && answer.Status < http.StatusInternalServerError {
		return answer.Wrong("the status is %d for an answer that took too long", answer.Status)
	}

	return bench.API().Get(ctx, countries+"FR").Is(http.StatusOK)
}

func letsAnAddressTakeMoreTime(ctx context.Context, bench Bench) error {
	return bench.API().Get(ctx, longPauses+"33").Is(http.StatusOK)
}
