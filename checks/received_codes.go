package checks

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/smtp"
)

// codeRequest is the answer to a person who asks for a code.
type codeRequest struct {
	ID        string    `json:"id"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// receivedCode is a code of an e-mail or of an SMS, with the identifier of the request that sent it.
type receivedCode struct{ requestID, digits string }

func (s authServer) askForCode(ctx context.Context, path, email string) api.Answer {
	return s.client.Post(ctx, path, objectOf(field("email", email)))
}

// receiveCode asks for a code for `memberEmail`, and reads it.
func (s authServer) receiveCode(ctx context.Context, path string) (receivedCode, error) {
	return s.receiveCodeAt(ctx, memberEmail, func() api.Answer { return s.askForCode(ctx, path, memberEmail) })
}

// receiveCodeAt reads the code in the e-mail that arrives next at this address.
func (s authServer) receiveCodeAt(ctx context.Context, email string, ask func() api.Answer) (receivedCode, error) {
	received := len(s.triesFor(email))

	var request codeRequest
	if err := ask().Read(http.StatusAccepted, &request); err != nil {
		return receivedCode{}, err
	}

	tries, err := s.waitForTries(ctx, received+1, email)
	if err != nil {
		return receivedCode{}, err
	}

	digits, err := codeIn(tries[received])

	return receivedCode{request.ID, digits}, err
}

func codeIn(sent smtp.Try) (string, error) {
	message, err := sent.Read()
	if err != nil {
		return "", err
	}

	return onlyCodeIn(message.Text)
}

// onlyCodeIn gives the only group of 8 digits of a message.
func onlyCodeIn(text string) (string, error) {
	found := codesInText(text)
	if len(found) != 1 {
		return "", fmt.Errorf("the message holds the codes %q, expected only one", found)
	}

	return found[0], nil
}

func codesIn(sent smtp.Try) ([]string, error) {
	message, err := sent.Read()

	return codesInText(message.Text), err
}

func codesInText(text string) []string {
	return regexp.MustCompile(`\b\d{8}\b`).FindAllString(text, -1)
}

// wrong gives another code of the same request. A code that never came stays empty: its own error says why.
func (c receivedCode) wrong() receivedCode {
	if c.digits == "" {
		return c
	}

	last := len(c.digits) - 1
	c.digits = c.digits[:last] + string('0'+(c.digits[last]-'0'+1)%10)

	return c
}

func (c receivedCode) body(more ...string) string {
	return objectOf(append([]string{field("id", c.requestID), field("code", c.digits)}, more...)...)
}
