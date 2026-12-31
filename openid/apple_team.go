package openid

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"
)

const (
	lengthOfAppleID         = 10
	longestSecretLifetime   = 15_777_000 * time.Second
	clockDifference         = time.Minute
	lengthOfSignatureNumber = 32
)

// AppleTeam is what Apple gives to a project: the ID of its team, a key, and the ID of this key.
type AppleTeam struct {
	ID, KeyID string
	private   *ecdsa.PrivateKey
}

// NewAppleTeam gives a new key to a new team.
func NewAppleTeam() (AppleTeam, error) {
	private, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)

	return AppleTeam{rand.Text()[:lengthOfAppleID], rand.Text()[:lengthOfAppleID], private}, err
}

// PrivateKey gives what holds the file `.p8`.
func (t AppleTeam) PrivateKey() (string, error) {
	written, err := x509.MarshalPKCS8PrivateKey(t.private)

	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: written})), err
}

type secretHeader struct {
	Algorithm string `json:"alg"`
	KeyID     string `json:"kid"`
}

type secretClaims struct {
	Issuer    string `json:"iss"`
	Subject   string `json:"sub"`
	Audience  string `json:"aud"`
	IssuedAt  int64  `json:"iat"`
	ExpiresAt int64  `json:"exp"`
}

// checkSecret reads a client secret as Apple describes it: a JWT that the key of the team signs with ES256.
func (t AppleTeam) checkSecret(secret, application string) error {
	parts := strings.Split(secret, ".")
	if len(parts) != 3 {
		return errors.New("the client_secret is not a signed JWT")
	}

	var (
		header secretHeader
		claims secretClaims
	)

	if err := errors.Join(readPart(parts[0], &header), readPart(parts[1], &claims)); err != nil {
		return err
	}

	if header != (secretHeader{"ES256", t.KeyID}) {
		return fmt.Errorf("the client_secret has the header %+v", header)
	}

	return errors.Join(t.checkClaims(claims, application), t.checkSignature(parts[0]+"."+parts[1], parts[2]))
}

func (t AppleTeam) checkClaims(claims secretClaims, application string) error {
	issued, expires := time.Unix(claims.IssuedAt, 0), time.Unix(claims.ExpiresAt, 0)
	isFor := claims.Issuer == t.ID && claims.Subject == application && claims.Audience == "https://"+appleHost
	isIssued := claims.IssuedAt > 0 && time.Until(issued) <= clockDifference

	if !isFor || !isIssued || time.Until(expires) <= 0 || time.Until(expires) > longestSecretLifetime {
		return fmt.Errorf("the client_secret of the team %s for %s says %+v", t.ID, application, claims)
	}

	return nil
}

// checkSignature reads the two numbers of ES256, one after the other (RFC 7518, section 3.4).
func (t AppleTeam) checkSignature(text, written string) error {
	signature, err := base64.RawURLEncoding.DecodeString(written)
	if err != nil || len(signature) != 2*lengthOfSignatureNumber {
		return errors.New("the signature of the client_secret is not one of ES256")
	}

	digest := sha256.Sum256([]byte(text))
	first := new(big.Int).SetBytes(signature[:lengthOfSignatureNumber])
	second := new(big.Int).SetBytes(signature[lengthOfSignatureNumber:])

	if !ecdsa.Verify(&t.private.PublicKey, digest[:], first, second) {
		return errors.New("the key of the team did not sign the client_secret")
	}

	return nil
}

func readPart(part string, into any) error {
	decoded, err := base64.RawURLEncoding.DecodeString(part)
	if err != nil {
		return fmt.Errorf("a part of the client_secret: %w", err)
	}

	return json.Unmarshal(decoded, into)
}
