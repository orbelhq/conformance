package checks

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

func refusesADurationOutOfItsLimits(ctx context.Context, server priceServer) error {
	address, err := server.createPrice(ctx)
	if err != nil {
		return err
	}

	if _, err = server.read(ctx, address); err != nil {
		return err
	}

	for _, path := range []string{"/instant-readings", "/too-long-readings"} {
		_, failed := server.failureOf(ctx, address+path)
		err = errors.Join(err, failed)
	}

	return err
}

// failureOf gives the line of the logs that tells why this address answers 500.
func (s priceServer) failureOf(ctx context.Context, address string) (program.Line, error) {
	answer := s.client.Get(ctx, address)
	if err := isInternalError(answer); err != nil {
		return nil, err
	}

	lines, err := s.process.Output.WaitForRequestLines(ctx, answer.RequestID)
	if err != nil {
		return nil, err
	}

	failure, err := failureIn(lines)
	if err != nil {
		return nil, fmt.Errorf("GET %s: %w", address, err)
	}

	return failure, nil
}

// refusesToKeepAText accepts both moments of the refusal: a compiler gives it at the start, the others when a caller
// reads.
func refusesToKeepAText(ctx context.Context, witness Witness) error {
	settings := program.Settings{"CACHE_STORE": "database"}

	server, err := witness.Program.Serve(ctx, settings)
	if err != nil {
		if refusal := (startRefusal{settings, []string{"PriceText"}}).check(ctx, witness); refusal != nil {
			return errors.Join(err, refusal)
		}

		return nil
	}

	return errors.Join(
		namesTheTextThatItRefuses(ctx, priceServer{server, api.Client{Address: server.Address}}),
		server.Kill(),
	)
}

func namesTheTextThatItRefuses(ctx context.Context, server priceServer) error {
	failure, err := server.failureOf(ctx, "/v1/price-texts")
	if err != nil {
		return err
	}

	if message := fmt.Sprint(failure["exception.message"]); !strings.Contains(message, "PriceText") {
		return fmt.Errorf("the failure does not name PriceText, which cannot be kept: %s", message)
	}

	return nil
}
