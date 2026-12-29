package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/orbelhq/conformance/api"
)

// toleratedDelay is what a busy machine may add to a limit.
const toleratedDelay = 4 * time.Second

func timeouts() []Check {
	return []Check{
		{Says: "cuts a caller that sends its headers for more than 5 seconds",
			Rules: []string{"P5"}, Step: 3, Run: cutsSlowHeaders},
		{Says: "cuts a caller that sends its body for more than 15 seconds",
			Rules: []string{"P5"}, Step: 3, Run: cutsASlowBody},
		{Says: "ends an answer that takes more than 30 seconds", Rules: []string{"P5", "H25"}, Step: 3, Run: endsASlowAnswer},
		{Says: "lets one address take more time", Rules: []string{"P22"}, Step: 3, Run: letsAnAddressTakeMoreTime},
	}
}

func cutsSlowHeaders(ctx context.Context, witness Witness) error {
	request := api.SlowRequest{
		Start:        "GET " + countries + "FR HTTP/1.1\r\nHost: witness\r\n",
		RepeatedPart: "X-Slow: 1\r\n",
	}

	return cutsASlowRequestAfter(ctx, witness, request, 5*time.Second)
}

func cutsASlowBody(ctx context.Context, witness Witness) error {
	head := "POST " + visits + " HTTP/1.1\r\nHost: witness\r\n" +
		"Content-Type: application/json\r\nContent-Length: 1000\r\n\r\n{"

	return cutsASlowRequestAfter(ctx, witness, api.SlowRequest{Start: head, RepeatedPart: " "}, 15*time.Second)
}

func cutsASlowRequestAfter(ctx context.Context, witness Witness, request api.SlowRequest, limit time.Duration) error {
	waited, err := witness.API().SendSlowly(ctx, request, limit+toleratedDelay)
	if err != nil {
		return err
	}

	if waited < limit-time.Second {
		return fmt.Errorf("the server left after %s, expected %s", waited, limit)
	}

	return nil
}

func endsASlowAnswer(ctx context.Context, witness Witness) error {
	limited, cancel := context.WithTimeout(ctx, 30*time.Second+toleratedDelay)
	defer cancel()

	answer := witness.API().Get(limited, pauses+"45")
	if errors.Is(answer.Failure(), context.DeadlineExceeded) {
		return errors.New("no end after 30 seconds")
	}

	if err := answer.RefusesWith(http.StatusInternalServerError, "internal"); err != nil {
		return err
	}

	return witness.API().Get(ctx, countries+"FR").Is(http.StatusOK)
}

func letsAnAddressTakeMoreTime(ctx context.Context, witness Witness) error {
	return witness.API().Get(ctx, longPauses+"33").Is(http.StatusOK)
}
