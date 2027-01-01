package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/webauthn"
)

// givesAPasskeyToOneAccount shows the same passkey as a new one to several requests. A real device never does.
func givesAPasskeyToOneAccount(ctx context.Context, server authServer) error {
	member, passkey, err := server.addPasskey(ctx)
	teammate, teammateErr := server.addTeammate(ctx)

	if err = errors.Join(err, teammateErr); err != nil {
		return err
	}

	return errors.Join(
		isKnownPasskey(teammate.addAgain(ctx, passkey)), isKnownPasskey(member.addAgain(ctx, passkey)),
		addToOneAccountAtOnce(ctx, member, teammate), server.signInWithPasskey(ctx, passkey).Is(http.StatusCreated),
	)
}

func isKnownPasskey(answer api.Answer) error {
	return answer.RefusesWith(http.StatusConflict, "passkey_exists")
}

// addToOneAccountAtOnce sends one new passkey several times for each user.
func addToOneAccountAtOnce(ctx context.Context, users ...user) error {
	const timesPerUser = 6

	shared, err := webauthn.New()
	if err != nil {
		return err
	}

	sends := make(chan func() api.Answer, timesPerUser*len(users))

	for number := range cap(sends) {
		send, sendErr := users[number%len(users)].prepareToAdd(ctx, shared)
		if sendErr != nil {
			return sendErr
		}

		sends <- send
	}

	answers := atOnce(cap(sends), func() api.Answer { return (<-sends)() })

	added, err := countOf(answers, http.StatusCreated, http.StatusConflict, http.StatusServiceUnavailable)
	if err == nil && added > 1 {
		err = fmt.Errorf("the same passkey was added %d times", added)
	}

	return errors.Join(err, checkEachWithStatus(answers, http.StatusConflict, isKnownPasskey))
}

func (u user) addAgain(ctx context.Context, passkey *webauthn.Passkey) api.Answer {
	send, err := u.prepareToAdd(ctx, passkey)
	if err != nil {
		return api.Failed(err)
	}

	return send()
}

// prepareToAdd asks for the request, and signs it. What it gives only sends the passkey.
func (u user) prepareToAdd(ctx context.Context, passkey *webauthn.Passkey) (func() api.Answer, error) {
	request, ceremony, err := u.prepareNewPasskey(ctx)
	if err != nil {
		return nil, err
	}

	credential, err := passkey.Create(ceremony)

	return func() api.Answer { return u.sendNewPasskey(ctx, request, credential) }, err
}
