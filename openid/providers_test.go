package openid

import (
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func startProviders(t *testing.T) (google, apple *Provider, handler http.Handler) {
	t.Helper()

	google, err := newProvider("https://"+googleHost, "https://"+googleKeysHost+"/oauth2/v3/certs")
	if err != nil {
		t.Fatal(err)
	}

	apple, err = newProvider("https://"+appleHost, "https://"+appleHost+"/auth/keys")
	if err != nil {
		t.Fatal(err)
	}

	return google, apple, routes(google, apple, new(AppleGrants))
}

func read[T any](t *testing.T, handler http.Handler, address string) T {
	t.Helper()

	answer := httptest.NewRecorder()
	handler.ServeHTTP(answer, httptest.NewRequestWithContext(t.Context(), http.MethodGet, address, http.NoBody))

	var document T
	if err := json.Unmarshal(answer.Body.Bytes(), &document); err != nil {
		t.Fatalf("%s answers %d: %v", address, answer.Code, err)
	}

	return document
}

func decode(t *testing.T, text string) []byte {
	t.Helper()

	content, err := base64.RawURLEncoding.DecodeString(text)
	if err != nil {
		t.Fatal(err)
	}

	return content
}

// publishedKeys follows the discovery document, as a library does.
func publishedKeys(t *testing.T, handler http.Handler, issuer string) map[string]*rsa.PublicKey {
	t.Helper()

	document := read[struct {
		Issuer string `json:"issuer"`
		Keys   string `json:"jwks_uri"`
	}](t, handler, issuer+"/.well-known/openid-configuration")

	if document.Issuer != issuer {
		t.Fatalf("the issuer is %q, expected %q", document.Issuer, issuer)
	}

	set := read[struct {
		Keys []struct{ Kid, N, E string }
	}](t, handler, document.Keys)

	found := map[string]*rsa.PublicKey{}
	for _, one := range set.Keys {
		found[one.Kid] = &rsa.PublicKey{
			N: new(big.Int).SetBytes(decode(t, one.N)), E: int(new(big.Int).SetBytes(decode(t, one.E)).Int64()),
		}
	}

	return found
}

func TestSignsWithAKeyThatItPublishes(t *testing.T) {
	google, apple, handler := startProviders(t)

	added, err := google.AddKey(RS256)
	if err != nil {
		t.Fatal(err)
	}

	changed := google.NewToken("a-subject", "an-application", "a-nonce")
	changed.UseKey(added)

	for _, one := range []struct {
		provider *Provider
		written  *Token
	}{{google, changed}, {apple, apple.NewToken("a-subject", "an-application", "a-nonce")}} {
		provider := one.provider

		token, err := one.written.Sign()
		if err != nil {
			t.Fatal(err)
		}

		parts := strings.Split(token, ".")

		var header struct{ Kid string }
		if err = json.Unmarshal(decode(t, parts[0]), &header); err != nil {
			t.Fatal(err)
		}

		digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
		key := publishedKeys(t, handler, provider.issuer)[header.Kid]

		if err = rsa.VerifyPKCS1v15(key, crypto.SHA256, digest[:], decode(t, parts[2])); err != nil {
			t.Error(err)
		}

		if provider.KeyReads() != 1 {
			t.Errorf("the keys were read %d times, expected 1", provider.KeyReads())
		}
	}
}
