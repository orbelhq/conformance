package openid

import (
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

const application = "an-application"

func startAppleGrants(t *testing.T) *AppleGrants {
	t.Helper()

	team, err := NewAppleTeam()
	if err != nil {
		t.Fatal(err)
	}

	apple, err := newProvider("https://"+appleHost, "https://"+appleHost+"/auth/keys")
	if err != nil {
		t.Fatal(err)
	}

	return &AppleGrants{Team: team, signer: apple}
}

// signSecret writes a client secret as a project does.
func signSecret(t *testing.T, signer AppleTeam, claims secretClaims) string {
	t.Helper()

	header, headerErr := json.Marshal(secretHeader{"ES256", signer.KeyID})
	content, contentErr := json.Marshal(claims)
	text := encode(header) + "." + encode(content)
	digest := sha256.Sum256([]byte(text))

	first, second, err := ecdsa.Sign(rand.Reader, signer.private, digest[:])
	if headerErr != nil || contentErr != nil || err != nil {
		t.Fatal(headerErr, contentErr, err)
	}

	signature := make([]byte, 2*lengthOfSignatureNumber)
	first.FillBytes(signature[:lengthOfSignatureNumber])
	second.FillBytes(signature[lengthOfSignatureNumber:])

	return text + "." + encode(signature)
}

func rightClaims(team AppleTeam) secretClaims {
	return secretClaims{
		Issuer: team.ID, Subject: application, Audience: "https://" + appleHost,
		IssuedAt: time.Now().Unix(), ExpiresAt: time.Now().Add(time.Minute).Unix(),
	}
}

// send adds who asks to the fields of the form.
func send(t *testing.T, answerTo http.HandlerFunc, fields url.Values) int {
	t.Helper()

	fields.Set("client_id", application)

	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader(fields.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	answer := httptest.NewRecorder()
	answerTo(answer, request)

	return answer.Code
}

func TestGivesOneTokenForACodeThenEndsIt(t *testing.T) {
	apple := startAppleGrants(t)
	secret := signSecret(t, apple.Team, rightClaims(apple.Team))
	given := apple.Add("a-subject", application)
	exchange := url.Values{"grant_type": {"authorization_code"}, "code": {given.Code}, "client_secret": {secret}}

	if first := send(t, apple.giveRefreshToken, exchange); first != http.StatusOK {
		t.Errorf("the code gives %d, expected 200", first)
	}

	if second := send(t, apple.giveRefreshToken, exchange); second != http.StatusBadRequest {
		t.Errorf("the code gives %d the second time, expected 400", second)
	}

	token, err := given.RefreshToken()
	if err != nil || given.CheckRevoked() == nil || given.CheckNotRevoked() != nil {
		t.Fatal("the token is not good after the exchange", err)
	}

	send(t, apple.revoke, url.Values{"token": {token}, "client_secret": {secret}})

	if err = given.CheckRevoked(); err != nil || given.CheckNotRevoked() == nil {
		t.Error("the token is still good after its end", err)
	}
}

func TestRefusesAWrongClientSecret(t *testing.T) {
	apple := startAppleGrants(t)
	stranger := startAppleGrants(t).Team
	stranger.KeyID = apple.Team.KeyID

	old, forAnother := rightClaims(apple.Team), rightClaims(apple.Team)
	old.ExpiresAt = time.Now().Add(-time.Minute).Unix()
	forAnother.Subject = "another-application"

	for name, secret := range map[string]string{
		"nothing": "", "an old one": signSecret(t, apple.Team, old),
		"one for another application": signSecret(t, apple.Team, forAnother),
		"one of another key":          signSecret(t, stranger, rightClaims(apple.Team)),
	} {
		given := apple.Add("a-subject", application)

		status := send(t, apple.giveRefreshToken, url.Values{
			"grant_type": {"authorization_code"}, "code": {given.Code}, "client_secret": {secret},
		})
		if _, err := given.RefreshToken(); status != http.StatusBadRequest || err == nil {
			t.Errorf("%s gives %d, expected 400", name, status)
		}
	}
}
