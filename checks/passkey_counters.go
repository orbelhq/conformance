package checks

import (
	"context"
	"errors"
	"net/http"

	"github.com/orbelhq/conformance/webauthn"
)

func refusesACounterThatGoesBack(ctx context.Context, server authServer) error {
	const first, last = 5, 9

	member, err := server.member().openSession(ctx)
	if err != nil {
		return err
	}

	passkey, answer := member.addChangedPasskey(ctx, countedAs(first))
	if err = answer.Is(http.StatusCreated); err != nil {
		return err
	}

	return errors.Join(
		server.signInChanged(ctx, passkey, countedAs(last)).Is(http.StatusCreated),
		isWrongPasskey(server.signInChanged(ctx, passkey, countedAs(last-1))),
		isWrongPasskey(server.signInChanged(ctx, passkey, countedAs(0))),
	)
}

func countedAs(counter uint32) func(*webauthn.Ceremony) {
	return func(ceremony *webauthn.Ceremony) { ceremony.Counter = counter }
}
