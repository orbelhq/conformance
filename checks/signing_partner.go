package checks

import (
	"context"
	"errors"
	"net/http"

	"github.com/orbelhq/conformance/api"
)

// transfers accepts a session or a signed request.
const transfers = "/v1/transfers"

// signingKey is the only answer that shows the secret of a key that signs.
type signingKey struct {
	ID            string `json:"id"`
	SigningSecret string `json:"signingSecret"`
}

// signingPartner is a user whose program signs its requests.
type signingPartner struct {
	keyOwner

	key signingKey
}

func (s apiKeyServer) createPartner(ctx context.Context) (signingPartner, error) {
	owner, err := s.createKeyOwner(ctx, sellerRole)
	if err != nil {
		return signingPartner{}, err
	}

	return owner.withSigningKey(ctx)
}

func (o keyOwner) withSigningKey(ctx context.Context, more ...string) (signingPartner, error) {
	partner := signingPartner{keyOwner: o}
	answer := o.requestKey(ctx, keyName, append(more, `"mustSign":true`)...)

	return partner, errors.Join(
		answer.Read(http.StatusCreated, &partner.key),
		answer.CheckHeader("Location", keys+"/"+partner.key.ID),
	)
}

// withWrongSecret gives the same partner, whose signatures are wrong.
func (p signingPartner) withWrongSecret() signingPartner {
	p.key.SigningSecret += "a"

	return p
}

// withPartner gives a check a user who has a key that signs.
func withPartner(run func(context.Context, signingPartner) error) func(context.Context, apiKeyServer) error {
	return func(ctx context.Context, server apiKeyServer) error {
		partner, err := server.createPartner(ctx)
		if err != nil {
			return err
		}

		return run(ctx, partner)
	}
}

func (p signingPartner) newSignature() *requestSignature {
	return newRequestSignature(p.client.Address, p.key)
}

// sendSigned sends the request with a new signature.
func (p signingPartner) sendSigned(ctx context.Context, request api.Request) api.Answer {
	return p.client.Send(ctx, p.newSignature().sign(request))
}

func (p signingPartner) readsTransfers(ctx context.Context) error {
	return p.sendSigned(ctx, readOfTransfers()).Is(http.StatusOK)
}

func (p signingPartner) cannotSign(ctx context.Context) error {
	return errors.Join(
		isUnauthenticated(p.sendSigned(ctx, readOfTransfers())),
		isUnauthenticated(p.sendSigned(ctx, transferOf(1))),
	)
}

// hasTransfers reads with the session how many transfers this user ordered.
func (p signingPartner) hasTransfers(ctx context.Context, expected int) error {
	var page struct {
		Items []struct {
			Amount int `json:"amount"`
		} `json:"items"`
	}

	answer := p.send(ctx, http.MethodGet, transfers, "")

	err := answer.Read(http.StatusOK, &page)
	if err == nil && len(page.Items) != expected {
		err = answer.Wrong("the user has %d transfers, expected %d", len(page.Items), expected)
	}

	return err
}
