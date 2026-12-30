package checks

import (
	"context"
	"strings"

	"github.com/orbelhq/conformance/api"
)

func refusesUnreadableSignatures(ctx context.Context, partner signingPartner) error {
	requests := map[string]api.Request{"two signatures": signedTwice(partner)}

	for name, change := range map[string]func(headers map[string]string){
		"no signature":          func(headers map[string]string) { delete(headers, "Signature") },
		"no parameters":         func(headers map[string]string) { delete(headers, "Signature-Input") },
		"an empty signature":    func(headers map[string]string) { headers["Signature"] = "client=::" },
		"another text":          func(headers map[string]string) { headers["Signature"] = "client=:not base64!:" },
		"half of the signature": func(headers map[string]string) { headers["Signature"] = headers["Signature"][:28] + ":" },
		"two labels": func(headers map[string]string) {
			headers["Signature"] = strings.Replace(headers["Signature"], "client=", "again=", 1)
		},
		"a list that never ends": func(headers map[string]string) { headers["Signature-Input"] = `client=("@method"` },
	} {
		request := partner.newSignature().sign(transferOf(1))
		change(request.Headers)
		requests[name] = request
	}

	return partner.refusesEach(ctx, requests)
}

// signedTwice writes two right signatures of the same request.
func signedTwice(partner signingPartner) api.Request {
	request := partner.newSignature().sign(transferOf(1))
	second := partner.newSignature()
	second.label = "again"

	for name, value := range second.sign(transferOf(1)).Headers {
		if strings.HasPrefix(name, "Signature") {
			request.Headers[name] += ", " + value
		}
	}

	return request
}
