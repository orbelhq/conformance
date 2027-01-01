package checks

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

func signedRequests() []Check {
	return []Check{
		{Says: "accepts a signed request on the routes that ask for it, in the name of the user of the key",
			Rules: []string{"J57", "J58", "J8"}, Step: 10, Run: onAPIKeyServer(nil, acceptsSignedRequests)},
		{Says: "accepts every signature that the rules allow",
			Rules: []string{"J58", "J59", "J60"}, Step: 10, Run: onAPIKeyServer(nil, withPartner(acceptsRightSignatures))},
		{Says: "refuses a key that does not sign, and a signed request, on the routes that do not accept them",
			Rules: []string{"J57", "J7"}, Step: 10, Run: onAPIKeyServer(nil, withPartner(refusesCallersNotAccepted))},
		{Says: "refuses to start with a route that accepts the keys that sign and those that do not",
			Rules: []string{"J57"}, Step: 10,
			Run: refusesFaultyWitness("both-kinds-of-keys", startRefusal{apiKeySettings(), []string{"/v1/greetings"}})},
		{Says: "gives no key that signs when no route accepts a signed request",
			Rules: []string{"J57"}, Step: 10,
			Run: onWitnessIn("plain-api-keys", onSQLiteProject(withAPIKeyServer(nil, givesNoSigningKey)))},
		{Says: "counts REQUESTS_PER_MINUTE for each key that signs, and the refused signatures for their address",
			Rules: []string{"J11", "H18"}, Step: 10,
			Run: onAPIKeyServer(program.Settings{"REQUESTS_PER_MINUTE": "4"}, withPartner(countsSignedRequests))},
		{Says: "refuses to start without the table of the nonces, and gives the command that writes it",
			Rules: []string{"J61", "K18"}, Step: 10, Run: onAPIKeyWitness(refusesWithoutMigrationOf(
				"signature_nonces", startRefusal{apiKeySettings(), []string{"orbel add api-keys"}},
			))},
	}
}

func acceptsSignedRequests(ctx context.Context, server apiKeyServer) error {
	partner, err := server.createPartner(ctx)
	if err != nil {
		return err
	}

	other, err := server.createPartner(ctx)

	return errors.Join(
		err,
		partner.sendSigned(ctx, transferOf(12)).Is(http.StatusCreated),
		partner.send(ctx, http.MethodPost, transfers, `{"amount":13}`).Is(http.StatusCreated),
		partner.hasTransfers(ctx, 2),
		partner.readsTransfers(ctx),
		partner.sendSigned(ctx, api.Request{Method: http.MethodGet, Path: transfers + "?limit=1"}).Is(http.StatusOK),
		other.hasTransfers(ctx, 0),
		isUnauthenticated(partner.client.Get(ctx, transfers)),
	)
}

func acceptsRightSignatures(ctx context.Context, partner signingPartner) error {
	// The clocks of the client and of the server can be five minutes apart.
	const almostFiveMinutes = 290 * time.Second

	rightSignatures := checkEach(map[string]func(*requestSignature){
		"a nonce of 22 characters":  func(s *requestSignature) { s.setText("nonce", newNonce(shortestNonce)) },
		"a nonce of 64 characters":  func(s *requestSignature) { s.setText("nonce", newNonce(longestNonce)) },
		"the name of the algorithm": func(s *requestSignature) { s.setText("alg", "hmac-sha256") },
		"an end that comes later":   func(s *requestSignature) { s.setExpires(time.Minute) },
		"a client that is late":     func(s *requestSignature) { s.setCreated(-almostFiveMinutes) },
		"a client that is early":    func(s *requestSignature) { s.setCreated(almostFiveMinutes) },
		"another label":             func(s *requestSignature) { s.label = "partner-1" },
		"another order":             func(s *requestSignature) { s.isReversed = true },
		"a header that nobody reads, without signature": func(s *requestSignature) {
			s.unsigned = []string{"accept-language"}
		},
	}, func(change func(*requestSignature)) error {
		signature := partner.newSignature()
		change(signature)

		request := transferOf(1)
		request.Headers = map[string]string{"Accept-Language": "fr"}

		return partner.client.Send(ctx, signature.sign(request)).Is(http.StatusCreated)
	})

	reads := readOfTransfers()
	reads.Headers = map[string]string{"X-Reference": "rent"}
	unread := partner.newSignature()
	unread.unsigned = []string{"x-reference"}

	// Only the route that orders a transfer reads this header.
	return errors.Join(rightSignatures, partner.client.Send(ctx, unread.sign(reads)).Is(http.StatusOK))
}

func refusesCallersNotAccepted(ctx context.Context, partner signingPartner) error {
	plain, err := partner.createKey(ctx, keyName)
	sendSigned := func(method, path, body string) api.Answer {
		return partner.sendSigned(ctx, api.Request{Method: method, Path: path, Body: body})
	}

	return errors.Join(
		err,
		isCallerNotAccepted(partner.sendWith(ctx, plain.Key, http.MethodGet, transfers)),
		isCallerNotAccepted(partner.sendWith(ctx, plain.Key, http.MethodPost, transfers)),
		isCallerNotAccepted(sendSigned(http.MethodGet, profile, "")),
		isCallerNotAccepted(sendSigned(http.MethodGet, privateProfile, "")),
		isCallerNotAccepted(sendSigned(http.MethodGet, keys, "")),
		isCallerNotAccepted(sendSigned(http.MethodPost, keys, "{"+field("name", keyName)+"}")),
		isCallerNotAccepted(sendSigned(http.MethodDelete, keys+"/"+partner.key.ID, "")),
		partner.readsTransfers(ctx),
	)
}

func givesNoSigningKey(ctx context.Context, server apiKeyServer) error {
	seller, key, err := server.createSellerWithKey(ctx)

	return errors.Join(
		err,
		seller.opensProfileWith(ctx, key.Key),
		seller.requestKey(ctx, keyName, `"mustSign":true`).Blames("mustSign: unknown_field"),
	)
}

func countsSignedRequests(ctx context.Context, partner signingPartner) error {
	other, err := partner.withSigningKey(ctx)
	if err != nil {
		return err
	}

	wrong := atOnce(12, func() api.Answer { return partner.withWrongSecret().sendSigned(ctx, readOfTransfers()) })

	refused, err := countOf(wrong, http.StatusTooManyRequests, http.StatusUnauthorized)
	if err == nil && refused == 0 {
		err = errors.New("12 wrong signatures came from one address, and none was refused with 429")
	}

	answers := atOnce(12, func() api.Answer { return partner.sendSigned(ctx, readOfTransfers()) })

	return errors.Join(
		err, checkEachWithStatus(wrong, http.StatusUnauthorized, isUnauthenticated),
		checkEachWithStatus(wrong, http.StatusTooManyRequests, isRateLimited),
		acceptsPerMinute(answers, 4), other.readsTransfers(ctx),
	)
}
