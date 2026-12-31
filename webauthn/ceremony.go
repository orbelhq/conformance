// Package webauthn is a device that holds passkeys, as the standard Web Authentication describes them.
package webauthn

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
)

const (
	// PersonIsPresent is the flag UP of the standard.
	PersonIsPresent = 0x01
	// PersonIsVerified is the flag UV: the device checked a finger, a face or its own code.
	PersonIsVerified = 0x04
	// IsShared is the flags BE and BS: the devices of the same person share the passkey.
	IsShared = 0x18

	holdsPasskey = 0x40

	creates = "webauthn.create"
	signsIn = "webauthn.get"

	// es256 is the algorithm that every device knows.
	es256 = -7

	required = "required"
)

// Ceremony is what the browser and the device answer to the options of a server. A check can change it: a real device
// would refuse.
type Ceremony struct {
	// Type says if the passkey is created, or signs in.
	Type      string
	Challenge string
	Domain    string
	Origin    string
	// IsInFrame says that another website shows this page in a frame. Some browsers do not say which one.
	IsInFrame bool
	TopOrigin string
	Flags     byte
	// Counter says how many times the passkey signed. It stays at 0 for most of them.
	Counter uint32

	userHandle string
}

// Options is what a server asks from the browser. It has the fields of a new passkey, and those of a sign in.
type Options struct {
	Challenge          string       `json:"challenge"`
	SignInDomain       string       `json:"rpId"`
	SignInVerification string       `json:"userVerification"`
	AllowedPasskeys    []Descriptor `json:"allowCredentials"`

	Site struct {
		Domain string `json:"id"`
	} `json:"rp"`
	User struct {
		Handle string `json:"id"`
		Name   string `json:"name"`
	} `json:"user"`
	Algorithms []struct {
		Number int `json:"alg"`
	} `json:"pubKeyCredParams"`
	Selection struct {
		Verification string `json:"userVerification"`
		ResidentKey  string `json:"residentKey"`
	} `json:"authenticatorSelection"`
}

// Descriptor names a passkey.
type Descriptor struct {
	ID string `json:"id"`
}

// ReadOptions reads what the browser reads with `JSON.parse(options)`.
func ReadOptions(text string) (Options, error) {
	var options Options

	err := json.Unmarshal([]byte(text), &options)
	if err == nil && options.Challenge == "" {
		err = errors.New("they have no challenge")
	}

	if err != nil {
		return options, fmt.Errorf("the options %q: %w", text, err)
	}

	return options, nil
}

// Creation is what an honest device answers to the options of a new passkey.
func (o Options) Creation() (Ceremony, error) {
	if !slices.ContainsFunc(o.Algorithms, func(one struct {
		Number int `json:"alg"`
	},
	) bool {
		return one.Number == es256
	}) {
		return Ceremony{}, errors.New("the options do not name ES256, the algorithm that every device knows")
	}

	if o.Selection.ResidentKey != required {
		return Ceremony{}, errors.New("the options do not require a passkey that signs in without saying who the user is")
	}

	ceremony := ceremonyOf(creates, o.Challenge, o.Site.Domain, o.Selection.Verification)
	ceremony.userHandle = o.User.Handle

	return ceremony, nil
}

// SignIn is what an honest device answers to the options of a sign in.
func (o Options) SignIn() Ceremony {
	return ceremonyOf(signsIn, o.Challenge, o.SignInDomain, o.SignInVerification)
}

// ceremonyOf verifies the person only when the options require it.
func ceremonyOf(kind, challenge, domain, verification string) Ceremony {
	ceremony := Ceremony{
		Type: kind, Challenge: challenge, Domain: domain, Origin: "https://" + domain, Flags: PersonIsPresent,
	}

	if verification == required {
		ceremony.Flags |= PersonIsVerified
	}

	return ceremony
}

// clientData is what the browser gives to the device, and the device signs.
func (c Ceremony) clientData() ([]byte, error) {
	written, err := json.Marshal(struct {
		Type        string `json:"type"`
		Challenge   string `json:"challenge"`
		Origin      string `json:"origin"`
		CrossOrigin bool   `json:"crossOrigin"`
		TopOrigin   string `json:"topOrigin,omitempty"`
	}{c.Type, c.Challenge, c.Origin, c.IsInFrame, c.TopOrigin})
	if err != nil {
		return nil, fmt.Errorf("the data of the client: %w", err)
	}

	return written, nil
}

func encode(content []byte) string { return base64.RawURLEncoding.EncodeToString(content) }
