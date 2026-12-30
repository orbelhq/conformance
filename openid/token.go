package openid

import (
	"crypto"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"time"
)

// IDToken is what the token says before its signature. A check can change each part.
type IDToken struct {
	Header map[string]any
	Claims map[string]any

	key *rsa.PrivateKey
}

// NewToken gives a right token of the provider, for this user of its own, this application and this nonce.
func (p *Provider) NewToken(subject, application, nonce string) *IDToken {
	key := p.firstKey()
	now := time.Now()

	return &IDToken{
		Header: map[string]any{"alg": "RS256", "typ": "JWT", "kid": key.id},
		Claims: map[string]any{
			"iss": p.issuer, "aud": application, "sub": subject, "nonce": nonce,
			"iat": now.Unix(), "exp": now.Add(time.Hour).Unix(),
		},
		key: key.private,
	}
}

// UseKey names another key of the provider, and signs with it.
func (t *IDToken) UseKey(other Key) {
	t.Header["kid"] = other.id
	t.key = other.private
}

// UseKeyOf signs with the key of another token.
func (t *IDToken) UseKeyOf(other *IDToken) { t.key = other.key }

// Sign gives the token that the application receives.
func (t *IDToken) Sign() (string, error) {
	return t.write(func(text []byte) ([]byte, error) {
		digest := sha256.Sum256(text)

		return rsa.SignPKCS1v15(rand.Reader, t.key, crypto.SHA256, digest[:])
	})
}

// SignWithAnotherAlgorithm signs well, with the right key and an algorithm that the provider never uses.
func (t *IDToken) SignWithAnotherAlgorithm() (string, error) {
	t.Header["alg"] = "RS512"

	return t.write(func(text []byte) ([]byte, error) {
		digest := sha512.Sum512(text)

		return rsa.SignPKCS1v15(rand.Reader, t.key, crypto.SHA512, digest[:])
	})
}

// WithoutSignature gives a token that says that nothing signs it.
func (t *IDToken) WithoutSignature() (string, error) {
	t.Header["alg"] = "none"

	return t.write(func([]byte) ([]byte, error) { return nil, nil })
}

// SignWithPublicKey signs as if the public key, which everybody can read, was a shared secret.
func (t *IDToken) SignWithPublicKey() (string, error) {
	t.Header["alg"] = "HS256"

	secret, err := publicPEM(&t.key.PublicKey)
	if err != nil {
		return "", err
	}

	return t.write(func(text []byte) ([]byte, error) {
		signature := hmac.New(sha256.New, secret)
		_, writeErr := signature.Write(text)

		return signature.Sum(nil), writeErr
	})
}

func (t *IDToken) write(sign func(text []byte) ([]byte, error)) (string, error) {
	text, err := t.text()
	if err != nil {
		return "", err
	}

	signature, err := sign([]byte(text))
	if err != nil {
		return "", fmt.Errorf("the signature of an ID token: %w", err)
	}

	return text + "." + encode(signature), nil
}

func (t *IDToken) text() (string, error) {
	header, err := json.Marshal(t.Header)
	if err != nil {
		return "", err
	}

	claims, err := json.Marshal(t.Claims)

	return encode(header) + "." + encode(claims), err
}

func encode(content []byte) string { return base64.RawURLEncoding.EncodeToString(content) }
