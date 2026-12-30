package webauthn_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/orbelhq/conformance/webauthn"
)

const optionsOfCreation = `{"challenge":"AAAA","rp":{"id":"example.com"},"user":{"id":"YWRh"},
	"pubKeyCredParams":[{"type":"public-key","alg":-8},{"type":"public-key","alg":-7}],
	"authenticatorSelection":{"residentKey":"required","userVerification":"required"}}`

func readOptions(t *testing.T, text string) webauthn.Options {
	t.Helper()

	options, err := webauthn.ReadOptions(text)
	if err != nil {
		t.Fatal(err)
	}

	return options
}

func TestVerifiesThePersonOnlyWhenTheOptionsRequireIt(t *testing.T) {
	t.Parallel()

	asked := readOptions(t, `{"challenge":"AAAA","rpId":"example.com","userVerification":"required"}`).SignIn()
	if asked.Flags != webauthn.PersonIsPresent|webauthn.PersonIsVerified || asked.Origin != "https://example.com" {
		t.Errorf("the device answered %+v", asked)
	}

	silent := readOptions(t, `{"challenge":"AAAA","rpId":"example.com"}`).SignIn()
	if silent.Flags != webauthn.PersonIsPresent {
		t.Errorf("the device verified the person, and nobody asked: %+v", silent)
	}
}

func TestRefusesOptionsThatADeviceCannotServe(t *testing.T) {
	t.Parallel()

	for name, change := range map[string][2]string{
		"no ES256":                     {`"alg":-7`, `"alg":-257`},
		"a passkey that must be named": {`"residentKey":"required"`, `"residentKey":"discouraged"`},
	} {
		options := readOptions(t, strings.Replace(optionsOfCreation, change[0], change[1], 1))
		if _, err := options.Creation(); err == nil {
			t.Errorf("%s: the device accepted the options", name)
		}
	}

	if _, err := webauthn.ReadOptions(`{"publicKey":{"challenge":"AAAA"}}`); err == nil {
		t.Error("the browser read options that are inside another object")
	}
}

func TestSignsInWithTheUserOfItsCreation(t *testing.T) {
	t.Parallel()

	creation, err := readOptions(t, optionsOfCreation).Creation()
	if err != nil {
		t.Fatal(err)
	}

	passkey, err := webauthn.New()
	if err != nil {
		t.Fatal(err)
	}

	if _, err = passkey.Create(creation); err != nil {
		t.Fatal(err)
	}

	signed, err := passkey.Sign(readOptions(t, `{"challenge":"AAAA","rpId":"example.com"}`).SignIn())
	if err != nil {
		t.Fatal(err)
	}

	var credential struct {
		ID       string `json:"id"`
		Response struct {
			UserHandle string `json:"userHandle"`
		} `json:"response"`
	}
	if err = json.Unmarshal([]byte(signed), &credential); err != nil {
		t.Fatal(err)
	}

	if credential.ID != passkey.ID || credential.Response.UserHandle != "YWRh" {
		t.Errorf("the device answered %+v", credential)
	}
}
