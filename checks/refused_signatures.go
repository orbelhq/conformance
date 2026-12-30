package checks

import (
	"context"
	"crypto/sha512"
	"encoding/base64"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/orbelhq/conformance/api"
)

func refusedSignatures() []Check {
	return []Check{
		{Says: "refuses a signature that is not complete, too old, over, or not in hmac-sha256",
			Rules: []string{"J58", "J60", "J62"}, Step: 10, Run: onAPIKeyServer(nil, withPartner(refusesWrongParameters))},
		{Says: "refuses a signature that cannot be read, and two signatures in one request",
			Rules: []string{"J58", "J62"}, Step: 10, Run: onAPIKeyServer(nil, withPartner(refusesUnreadableSignatures))},
		{Says: "refuses a signature that leaves out what changes the effect of a request",
			Rules: []string{"J59", "J62"}, Step: 10, Run: onAPIKeyServer(nil, withPartner(refusesUnsignedParts))},
		{Says: "refuses a request that changed after its signature",
			Rules: []string{"J59", "J60", "J62"}, Step: 10, Run: onAPIKeyServer(nil, withPartner(refusesChangedRequests))},
		{Says: "refuses a wrong signature before it reads the body",
			Rules: []string{"J60"}, Step: 10, Run: onAPIKeyServer(nil, withPartner(refusesBeforeTheBody))},
		{Says: "says in the logs why a signature is refused, and never in the answer",
			Rules: []string{"J62"}, Step: 10, Run: onAPIKeyServer(nil, saysTheReasonInTheLogs)},
	}
}

// refusesEach checks that no answer accepts one of these requests, nor says why, and that no action ran.
func (p signingPartner) refusesEach(ctx context.Context, requests map[string]api.Request) error {
	bodies := map[string]bool{}
	refusals := checkEach(requests, func(request api.Request) error {
		answer := p.client.Send(ctx, request)
		bodies[bodyWithoutRequestID(answer)] = true

		return isUnauthenticated(answer)
	})

	return errors.Join(
		refusals,
		sayTheSame(bodies),
		p.hasTransfers(ctx, 0),
		p.sendSigned(ctx, transferOf(1)).Is(http.StatusCreated),
	)
}

func bodyWithoutRequestID(answer api.Answer) string {
	return strings.ReplaceAll(answer.Body, answer.RequestID, "")
}

// sayTheSame checks that the refused signatures all have the same answer.
func sayTheSame(bodies map[string]bool) error {
	if len(bodies) == 1 {
		return nil
	}

	return fmt.Errorf("the answers tell the reasons apart: %q", slices.Collect(maps.Keys(bodies)))
}

func refusesWrongParameters(ctx context.Context, partner signingPartner) error {
	const overFiveMinutes = 330 * time.Second

	requests := map[string]api.Request{}

	for name, change := range map[string]func(*requestSignature){
		"no date":                  func(s *requestSignature) { delete(s.parameters, "created") },
		"no key":                   func(s *requestSignature) { delete(s.parameters, "keyid") },
		"no nonce":                 func(s *requestSignature) { delete(s.parameters, "nonce") },
		"a nonce of 21 characters": func(s *requestSignature) { s.setText("nonce", newNonce(shortestNonce-1)) },
		"a nonce of 65 characters": func(s *requestSignature) { s.setText("nonce", newNonce(longestNonce+1)) },
		"an old signature":         func(s *requestSignature) { s.setCreated(-overFiveMinutes) },
		"a date that comes later":  func(s *requestSignature) { s.setCreated(overFiveMinutes) },
		"an end that is over": func(s *requestSignature) {
			s.setCreated(-time.Minute)
			s.setExpires(-2 * time.Second)
		},
		"another algorithm": func(s *requestSignature) { s.setText("alg", "hmac-sha512") },
		"an unknown key":    func(s *requestSignature) { s.setText("keyid", "01a2bebf-bad9-7eff-9eb7-f547342e8c61") },
		"another server":    func(s *requestSignature) { s.authority = "another.example.com" },
	} {
		signature := partner.newSignature()
		change(signature)
		requests[name] = signature.sign(transferOf(1))
	}

	requests["another secret"] = partner.withWrongSecret().newSignature().sign(transferOf(1))

	return partner.refusesEach(ctx, requests)
}

// transferWithEveryHeader sends all the headers that must be signed.
func transferWithEveryHeader() api.Request {
	request := transferOf(1)
	request.Headers = map[string]string{
		"Idempotency-Key": newIdempotencyKey(), "If-Match": `"1"`, "If-None-Match": `"2"`,
	}

	return request
}

// acceptsEveryHeader checks that such a request is refused only when its signature is wrong. What the core then says of
// these headers is not a question of signature.
func (p signingPartner) acceptsEveryHeader(ctx context.Context) error {
	answer := p.sendSigned(ctx, transferWithEveryHeader())
	if answer.Status == http.StatusUnauthorized {
		return answer.Wrong("a right signature is refused")
	}

	return answer.Failure()
}

func refusesUnsignedParts(ctx context.Context, partner signingPartner) error {
	requests := map[string]api.Request{}

	for _, name := range []string{
		"@method", "@authority", "@path", "@query",
		"content-type", "content-digest", "idempotency-key", "if-match", "if-none-match",
	} {
		signature := partner.newSignature()
		signature.unsigned = []string{name}
		requests[name] = signature.sign(transferWithEveryHeader())
	}

	return errors.Join(partner.refusesEach(ctx, requests), partner.acceptsEveryHeader(ctx))
}

func refusesChangedRequests(ctx context.Context, partner signingPartner) error {
	requests := map[string]api.Request{}

	for name, change := range map[string]func(*api.Request){
		"another method":              func(r *api.Request) { r.Method = http.MethodGet },
		"another query":               func(r *api.Request) { r.Path += "?amount=2" },
		"another body":                func(r *api.Request) { r.Body = transferOf(2).Body },
		"another body and its digest": func(r *api.Request) { *r = withBody(*r, transferOf(2).Body) },
		"no body":                     func(r *api.Request) { r.Body = "" },
		"another type":                func(r *api.Request) { r.Headers["Content-Type"] = "text/plain" },
		"another idempotency key":     func(r *api.Request) { r.Headers["Idempotency-Key"] = newIdempotencyKey() },
		"no idempotency key":          func(r *api.Request) { delete(r.Headers, "Idempotency-Key") },
		"another version":             func(r *api.Request) { r.Headers["If-Match"] = `"3"` },
	} {
		request := partner.newSignature().sign(transferWithEveryHeader())
		change(&request)
		requests[name] = request
	}

	requests["a body without a digest"] = withoutDigest(partner)
	requests["a digest in SHA-512 only"] = withAnotherDigest(partner)
	requests["another path"] = readOfAnotherTransfer(partner)

	return partner.refusesEach(ctx, requests)
}

// readOfAnotherTransfer signs the address of one transfer, and sends the one of another.
func readOfAnotherTransfer(partner signingPartner) api.Request {
	const transfer = transfers + "/01a2bebf-bad9-7eff-9eb7-f547342e8c6"

	request := partner.newSignature().sign(api.Request{Method: http.MethodGet, Path: transfer + "1"})
	request.Path = transfer + "2"

	return request
}

func withBody(request api.Request, body string) api.Request {
	request.Body = body
	request.Headers["Content-Digest"] = contentDigestOf(body)

	return request
}

func withoutDigest(partner signingPartner) api.Request {
	signature := partner.newSignature()
	signature.unsigned = []string{"content-digest"}

	request := signature.sign(transferOf(1))
	delete(request.Headers, "Content-Digest")

	return request
}

// withAnotherDigest signs a right digest, which is not in the algorithm that the rules ask for.
func withAnotherDigest(partner signingPartner) api.Request {
	request := transferOf(1)
	hash := sha512.Sum512([]byte(request.Body))
	request.Headers = map[string]string{
		"Content-Digest": "sha-512=:" + base64.StdEncoding.EncodeToString(hash[:]) + ":",
	}

	return partner.newSignature().sign(request)
}

// refusesBeforeTheBody sends headers that announce a body, and no body.
func refusesBeforeTheBody(ctx context.Context, partner signingPartner) error {
	request := partner.withWrongSecret().newSignature().sign(transferOf(1))
	// The client writes this one itself.
	delete(request.Headers, "Content-Type")

	status, err := partner.client.SendHeadersOnly(ctx, request, 1<<19)
	if err == nil && status != http.StatusUnauthorized {
		err = fmt.Errorf("the status is %d, expected 401", status)
	}

	return err
}
