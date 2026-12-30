package checks

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/orbelhq/conformance/api"
)

const (
	sessions        = "/v1/sessions"
	currentSession  = sessions + "/current"
	passwordChanges = "/v1/password-changes"

	replacementPassword = "nine blue doors of the user"
	wrongPassword       = "not the password of anybody"
)

// user calls the API with an email, a password, and the token of a session once it is open.
type user struct {
	client   api.Client
	email    string
	password string
	token    string
}

type newSession struct {
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// credentials is the body of a sign in, with more fields when they are given.
func (u user) credentials(more ...string) string {
	body := field("email", u.email) + "," + field("password", u.password)
	for _, one := range more {
		body += "," + one
	}

	return "{" + body + "}"
}

func (u user) signIn(ctx context.Context, more ...string) api.Answer {
	return u.client.Post(ctx, sessions, u.credentials(more...))
}

func (u user) signInFrom(ctx context.Context, address string) api.Answer {
	request := api.Request{Method: http.MethodPost, Path: sessions, Body: u.credentials()}

	return addressedCaller{u.client, address}.send(ctx, request)
}

// openSession gives the same user, with the token of one more session.
func (u user) openSession(ctx context.Context, more ...string) (user, error) {
	return u.withTokenOf(u.signIn(ctx, more...))
}

func (u user) withTokenOf(answer api.Answer) (user, error) {
	var opened newSession

	err := errors.Join(answer.Read(http.StatusCreated, &opened), answer.CheckHeader("Location", currentSession))
	u.token = opened.Token

	return u, err
}

func (u user) send(ctx context.Context, method, path, body string) api.Answer {
	return u.client.Send(ctx, api.Request{Method: method, Path: path, Body: body, Headers: u.authorization()})
}

func (u user) authorization() map[string]string {
	return map[string]string{"Authorization": "Bearer " + u.token}
}

func (u user) changePassword(ctx context.Context, next string) api.Answer {
	return u.send(
		ctx,
		http.MethodPost,
		passwordChanges,
		"{"+field("currentPassword", u.password)+","+field("newPassword", next)+"}",
	)
}

// replacePassword gives the same user, signed in again with the new password.
func (u user) replacePassword(ctx context.Context, next string) (user, error) {
	err := u.changePassword(ctx, next).Is(http.StatusNoContent)
	u.password = next

	signedIn, signInErr := u.openSession(ctx)

	return signedIn, errors.Join(err, signInErr)
}

func (u user) isSignedIn(ctx context.Context) error {
	return u.send(ctx, http.MethodGet, sessions, "").Is(http.StatusOK)
}

func (u user) isSignedOut(ctx context.Context) error {
	return u.send(ctx, http.MethodGet, sessions, "").RefusesWith(http.StatusUnauthorized, "unauthenticated")
}

func (u user) cannotSignIn(ctx context.Context) error {
	return hasWrongCredentials(u.signIn(ctx))
}

func hasWrongCredentials(answer api.Answer) error {
	return answer.RefusesWith(http.StatusUnauthorized, "wrong_credentials")
}

// createNote gives the address of a new note, and the identifier of its owner.
func (u user) createNote(ctx context.Context) (address, ownerID string, err error) {
	var note struct {
		ID      string `json:"id"`
		OwnerID string `json:"ownerId"`
	}

	err = u.send(ctx, http.MethodPost, notes, "{"+field("text", "hello")+"}").Read(http.StatusCreated, &note)

	return notes + "/" + note.ID, note.OwnerID, err
}

// listOf gives the first page of a list, as this user sees it.
func listOf[Item any](ctx context.Context, u user, path string) ([]Item, error) {
	var page struct {
		Items []Item `json:"items"`
	}

	err := u.send(ctx, http.MethodGet, path, "").Read(http.StatusOK, &page)

	return page.Items, err
}
