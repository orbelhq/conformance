package openid

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"math/big"
	"net/http"
	"sync"
)

const bitsOfKey = 2048

// Provider plays Google or Apple: it signs ID tokens, and publishes the keys that check them.
type Provider struct {
	issuer      string
	keysAddress string

	mutex    sync.Mutex
	keys     []Key
	reads    int
	isBroken bool
}

// Key signs ID tokens.
type Key struct {
	id      string
	private *rsa.PrivateKey
}

func newProvider(issuer, keysAddress string) (*Provider, error) {
	provider := &Provider{issuer: issuer, keysAddress: keysAddress}

	_, err := provider.AddKey()

	return provider, err
}

// AddKey publishes one more key. The first one still signs, until a token is told to take the new one.
func (p *Provider) AddKey() (Key, error) {
	private, err := rsa.GenerateKey(rand.Reader, bitsOfKey)
	if err != nil {
		return Key{}, err
	}

	p.mutex.Lock()
	defer p.mutex.Unlock()

	added := Key{rand.Text(), private}
	p.keys = append(p.keys, added)

	return added, nil
}

// KeyReads counts how many times the keys were read.
func (p *Provider) KeyReads() int {
	p.mutex.Lock()
	defer p.mutex.Unlock()

	return p.reads
}

// HideKeys answers 503 to those who read the keys, until ShowKeysAgain.
func (p *Provider) HideKeys() { p.setBroken(true) }

// ShowKeysAgain ends HideKeys.
func (p *Provider) ShowKeysAgain() { p.setBroken(false) }

func (p *Provider) setBroken(isBroken bool) {
	p.mutex.Lock()
	defer p.mutex.Unlock()

	p.isBroken = isBroken
}

func (p *Provider) firstKey() Key {
	p.mutex.Lock()
	defer p.mutex.Unlock()

	return p.keys[0]
}

// showKeys answers with a JSON Web Key Set (RFC 7517).
func (p *Provider) showKeys(answer http.ResponseWriter, _ *http.Request) {
	p.mutex.Lock()
	defer p.mutex.Unlock()

	p.reads++

	if p.isBroken {
		answer.WriteHeader(http.StatusServiceUnavailable)

		return
	}

	shown := []map[string]string{}

	for _, key := range p.keys {
		exponent := big.NewInt(int64(key.private.E))
		shown = append(shown, map[string]string{
			"kty": "RSA", "use": "sig", "alg": "RS256", "kid": key.id,
			"n": encode(key.private.N.Bytes()), "e": encode(exponent.Bytes()),
		})
	}

	writeJSON(answer, map[string]any{"keys": shown})
}

// showDiscovery answers with the document of OpenID Connect that says where everything is.
func (p *Provider) showDiscovery(answer http.ResponseWriter, _ *http.Request) {
	writeJSON(answer, map[string]any{
		"issuer": p.issuer, "jwks_uri": p.keysAddress,
		"authorization_endpoint": p.issuer + "/auth/authorize", "token_endpoint": p.issuer + "/auth/token",
		"response_types_supported": []string{"code"}, "subject_types_supported": []string{"public"},
		"id_token_signing_alg_values_supported": []string{"RS256"},
		"scopes_supported":                      []string{"openid", "email"},
		"claims_supported":                      []string{"aud", "email", "email_verified", "exp", "iat", "iss", "sub"},
	})
}

func publicPEM(key *rsa.PublicKey) ([]byte, error) {
	written, err := x509.MarshalPKIXPublicKey(key)
	if err != nil {
		return nil, errors.New("a public key cannot be written")
	}

	return pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: written}), nil
}
