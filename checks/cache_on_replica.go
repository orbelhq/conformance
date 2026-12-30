package checks

import (
	"context"
	"errors"
	"fmt"

	"github.com/orbelhq/conformance/program"
)

func readsTheReplicaWithoutTheCache(ctx context.Context, own project) error {
	return own.withServer(
		ctx, program.Settings{"CACHE_STORE": "database"}, func(ctx context.Context, running projectServer) error {
			server := priceServer{running.process, running.client}

			return errors.Join(server.copiesTakeNothing(ctx), server.copiesKeepNothing(ctx))
		},
	)
}

// copiesTakeNothing asks for a price that the cache holds and that the replica never received.
func (s priceServer) copiesTakeNothing(ctx context.Context) error {
	address, err := s.createPrice(ctx)
	if err != nil {
		return err
	}

	if err = s.keeps(ctx, address); err != nil {
		return err
	}

	copied, err := s.read(ctx, address+"/copies")
	if err == nil && copied.Amount != 0 {
		err = fmt.Errorf("the route of the replica answers %d, which comes from the cache: expected 0", copied.Amount)
	}

	return err
}

func (s priceServer) copiesKeepNothing(ctx context.Context) error {
	address, err := s.createPrice(ctx)
	if err != nil {
		return err
	}

	isKept, err := s.readTwice(ctx, address+"/copies")
	if err == nil && isKept {
		err = errors.New("the route of the replica kept its answer in the cache")
	}

	price, readErr := s.read(ctx, address)
	if readErr == nil && price.Amount != 5 {
		readErr = fmt.Errorf("the cache gives %d, which the late replica answered: expected 5", price.Amount)
	}

	return errors.Join(err, readErr)
}
