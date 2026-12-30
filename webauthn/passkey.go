package webauthn

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/binary"
	"encoding/json"
	"fmt"

	"github.com/fxamacker/cbor/v2"
)

const (
	sizeOfID         = 32
	sizeOfCoordinate = 32
	sizeOfModelID    = 16
	sizeOfCounter    = 4
)

// Passkey is a pair of keys in a device. It belongs to the user of its creation.
type Passkey struct {
	ID string
	// UserHandle is what the server called this user. The signature does not cover it.
	UserHandle string

	key   *ecdsa.PrivateKey
	rawID []byte
}

// New makes the keys of a passkey, which no server knows yet.
func New() (*Passkey, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("the key of a passkey: %w", err)
	}

	id := make([]byte, sizeOfID)
	if _, err = rand.Read(id); err != nil {
		return nil, fmt.Errorf("the ID of a passkey: %w", err)
	}

	return &Passkey{ID: encode(id), key: key, rawID: id}, nil
}

// Forge gives a passkey that has the ID of this one, and another key.
func (p *Passkey) Forge() (*Passkey, error) {
	forged, err := New()
	if err != nil {
		return nil, err
	}

	forged.ID, forged.rawID, forged.UserHandle = p.ID, p.rawID, p.UserHandle

	return forged, nil
}

// Create shows the passkey as a new one, and gives what `JSON.stringify(credential)` gives in a browser. A real device
// makes another passkey each time.
func (p *Passkey) Create(ceremony Ceremony) (string, error) {
	p.UserHandle = ceremony.userHandle

	publicKey, err := p.publicKey()
	if err != nil {
		return "", err
	}

	data := ceremony.authenticatorData(holdsPasskey)
	data = append(data, make([]byte, sizeOfModelID)...)
	data = binary.BigEndian.AppendUint16(data, sizeOfID)
	data = append(append(data, p.rawID...), publicKey...)

	attestation, err := inCBOR(map[string]any{"fmt": "none", "attStmt": map[string]any{}, "authData": data})
	if err != nil {
		return "", err
	}

	clientData, err := ceremony.clientData()
	if err != nil {
		return "", err
	}

	exported, err := x509.MarshalPKIXPublicKey(&p.key.PublicKey)
	if err != nil {
		return "", fmt.Errorf("the public key of a passkey: %w", err)
	}

	return p.credential(map[string]any{
		"clientDataJSON": encode(clientData), "attestationObject": encode(attestation), "transports": []string{"internal"},
		"authenticatorData": encode(data), "publicKey": encode(exported), "publicKeyAlgorithm": es256,
	})
}

// Sign proves that the device holds the passkey, and gives what `JSON.stringify(credential)` gives in a browser.
func (p *Passkey) Sign(ceremony Ceremony) (string, error) {
	clientData, err := ceremony.clientData()
	if err != nil {
		return "", err
	}

	data := ceremony.authenticatorData(0)
	hash := sha256.Sum256(clientData)
	digest := sha256.Sum256(append(data[:len(data):len(data)], hash[:]...))

	signature, err := ecdsa.SignASN1(rand.Reader, p.key, digest[:])
	if err != nil {
		return "", fmt.Errorf("the signature of a passkey: %w", err)
	}

	return p.credential(map[string]any{
		"clientDataJSON": encode(clientData), "authenticatorData": encode(data), "signature": encode(signature),
		"userHandle": p.UserHandle,
	})
}

// publicKey writes the key in the format COSE of RFC 9053: 2 is its kind, 1 its curve, then come its two coordinates.
func (p *Passkey) publicKey() ([]byte, error) {
	point, err := p.key.PublicKey.Bytes()
	if err != nil {
		return nil, fmt.Errorf("the public key of a passkey: %w", err)
	}

	x, y := point[1:1+sizeOfCoordinate], point[1+sizeOfCoordinate:]

	return inCBOR(map[int]any{1: 2, 3: es256, -1: 1, -2: x, -3: y})
}

// authenticatorData holds a counter that stays at 0, as most passkeys do.
func (c Ceremony) authenticatorData(more byte) []byte {
	domain := sha256.Sum256([]byte(c.Domain))

	return append(append(domain[:], c.Flags|more), make([]byte, sizeOfCounter)...)
}

func (p *Passkey) credential(response map[string]any) (string, error) {
	written, err := json.Marshal(map[string]any{
		"id": p.ID, "rawId": p.ID, "type": "public-key", "response": response,
		"authenticatorAttachment": "platform", "clientExtensionResults": map[string]any{},
	})
	if err != nil {
		return "", fmt.Errorf("the answer of a passkey: %w", err)
	}

	return string(written), nil
}

func inCBOR(value any) ([]byte, error) {
	mode, err := cbor.CTAP2EncOptions().EncMode()
	if err != nil {
		return nil, fmt.Errorf("the format CBOR: %w", err)
	}

	written, err := mode.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("a value in CBOR: %w", err)
	}

	return written, nil
}
