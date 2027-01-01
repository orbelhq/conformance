package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

func signatureReplays() []Check {
	return append(
		[]Check{
			{Says: "accepts a new signature with the same Idempotency-Key, and does the work once",
				Rules: []string{"J61", "H10"}, Step: 10, Run: onAPIKeyServer(
					program.Settings{"IDEMPOTENCY_STORE": "database"}, withPartner(signsARetry),
				)},
			{Says: "lets a nonce serve once, even after a wrong signature had it",
				Rules: []string{"J60", "J61"}, Step: 10, Run: onAPIKeyServer(nil, withPartner(usesANonceOnce))},
			{Says: "lets two keys use the same nonce",
				Rules: []string{"J61"}, Step: 10, Run: onAPIKeyServer(nil, withPartner(sharesANonce))},
		},
		onEachDatabaseWithAPIKeys(
			Check{Says: "runs a signed write once, and lets a signed read come again",
				Rules: []string{"J61", "D6"}, Step: 10},
			refusesReplayedWrites,
		)...,
	)
}

func refusesReplayedWrites(ctx context.Context, server apiKeyServer) error {
	partner, err := server.createPartner(ctx)
	if err != nil {
		return err
	}

	read := partner.newSignature().sign(readOfTransfers())

	return errors.Join(
		partner.writesOnceAtOnce(ctx),
		partner.refusesAfterAFailure(ctx),
		partner.client.Send(ctx, read).Is(http.StatusOK),
		partner.client.Send(ctx, read).Is(http.StatusOK),
	)
}

// writesOnceAtOnce sends one signed request many times. A core can answer 503 while the others hold
// the database, even to the one whose nonce it kept.
func (p signingPartner) writesOnceAtOnce(ctx context.Context) error {
	request := p.newSignature().sign(transferOf(1))
	answers := atOnce(8, func() api.Answer { return p.client.Send(ctx, request) })

	created, err := countOf(answers, http.StatusCreated, http.StatusUnauthorized, http.StatusServiceUnavailable)
	if err == nil && created > 1 {
		err = fmt.Errorf("one signed request created %d transfers", created)
	}

	return errors.Join(
		err, checkEachWithStatus(answers, http.StatusUnauthorized, isUnauthenticated),
		isUnauthenticated(p.client.Send(ctx, request)), p.hasTransfers(ctx, created),
	)
}

// refusesAfterAFailure shows that the transaction of the action does not undo the nonce.
func (p signingPartner) refusesAfterAFailure(ctx context.Context) error {
	request := p.newSignature().sign(transferOf(0))

	return errors.Join(
		p.client.Send(ctx, request).RefusesWith(http.StatusConflict, "empty_transfer"),
		isUnauthenticated(p.client.Send(ctx, request)),
	)
}

// usesANonceOnce sends one nonce with a wrong signature, then with two right ones that are not the same.
func usesANonceOnce(ctx context.Context, partner signingPartner) error {
	nonce := newNonce(shortestNonce)

	return errors.Join(
		isUnauthenticated(partner.withWrongSecret().transferWith(ctx, nonce, 1)),
		partner.transferWith(ctx, nonce, 1).Is(http.StatusCreated),
		isUnauthenticated(partner.transferWith(ctx, nonce, 2)),
	)
}

// transferWith signs a transfer with this nonce.
func (p signingPartner) transferWith(ctx context.Context, nonce string, amount int) api.Answer {
	signature := p.newSignature()
	signature.setText("nonce", nonce)

	return p.client.Send(ctx, signature.sign(transferOf(amount)))
}

func sharesANonce(ctx context.Context, partner signingPartner) error {
	other, err := partner.withSigningKey(ctx)
	nonce := newNonce(shortestNonce)

	return errors.Join(
		err,
		partner.transferWith(ctx, nonce, 1).Is(http.StatusCreated),
		other.transferWith(ctx, nonce, 1).Is(http.StatusCreated),
		isUnauthenticated(other.transferWith(ctx, nonce, 1)),
	)
}

func signsARetry(ctx context.Context, partner signingPartner) error {
	request := transferOf(1)
	request.Headers = map[string]string{"Idempotency-Key": newIdempotencyKey()}

	first := partner.sendSigned(ctx, request)
	again := partner.sendSigned(ctx, request)

	err := errors.Join(
		first.Is(http.StatusCreated), again.Is(http.StatusCreated), partner.hasTransfers(ctx, 1),
	)
	if err == nil && first.Body != again.Body {
		err = again.Wrong("the answer is not the first one: %s", first.Body)
	}

	return err
}
