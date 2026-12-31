package openid

import (
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sync"
)

const formLimit = 64 * 1024

// AppleGrants plays the two addresses of Apple where a project changes a code for a refresh token, then ends it.
type AppleGrants struct {
	// Team is the project that Apple knows.
	Team AppleTeam

	signer *Provider
	mutex  sync.Mutex
	all    []*AppleGrant
}

// AppleGrant is one time that a person pressed the button of Apple, in one application of the team.
type AppleGrant struct {
	// Code is what the application sends with the ID token.
	Code string

	subject, application string

	all          *AppleGrants
	refreshToken string
	refusals     []error
	silences     int
	calls        int
	isRevoked    bool
}

// Add gives a new code to an application of the team, for this person.
func (a *AppleGrants) Add(subject, application string) *AppleGrant {
	a.mutex.Lock()
	defer a.mutex.Unlock()

	added := &AppleGrant{Code: rand.Text(), subject: subject, application: application, all: a}
	a.all = append(a.all, added)

	return added
}

// RefreshToken gives the token that the project received for the code.
func (g *AppleGrant) RefreshToken() (string, error) {
	g.all.mutex.Lock()
	defer g.all.mutex.Unlock()

	if g.refreshToken == "" {
		return "", g.failure(errors.New("nobody changed the code of Apple for a refresh token"))
	}

	return g.refreshToken, nil
}

// StaySilent leaves the next requests about this grant without an answer.
func (g *AppleGrant) StaySilent(times int) {
	g.all.mutex.Lock()
	defer g.all.mutex.Unlock()

	g.silences = times
}

// CheckRevoked says why the token is still good.
func (g *AppleGrant) CheckRevoked() error {
	g.all.mutex.Lock()
	defer g.all.mutex.Unlock()

	if g.isRevoked {
		return nil
	}

	return g.failure(fmt.Errorf("the token of Apple is still good after %d requests to end it", g.calls))
}

// CheckNotRevoked refuses even a request that had no answer.
func (g *AppleGrant) CheckNotRevoked() error {
	g.all.mutex.Lock()
	defer g.all.mutex.Unlock()

	if g.calls > 0 || g.isRevoked {
		return fmt.Errorf("the token of Apple should still be good, and had %d requests to end it", g.calls)
	}

	return nil
}

func (g *AppleGrant) failure(err error) error {
	return errors.Join(append(slices.Clone(g.refusals), err)...)
}

// giveRefreshToken answers to `POST /auth/token`. A code serves once.
func (a *AppleGrants) giveRefreshToken(answer http.ResponseWriter, request *http.Request) {
	code := readForm(answer, request, "code")

	a.mutex.Lock()
	found := a.find(func(one *AppleGrant) bool { return one.Code == code && one.refreshToken == "" })
	isSilent := found.usesASilence()

	if !isSilent {
		defer a.mutex.Unlock()

		a.exchange(answer, request, found)

		return
	}

	a.mutex.Unlock()
	<-request.Context().Done()
}

func (a *AppleGrants) exchange(answer http.ResponseWriter, request *http.Request, found *AppleGrant) {
	if found == nil || request.PostForm.Get("grant_type") != "authorization_code" {
		refuse(answer, "invalid_grant")

		return
	}

	if !found.accepts(request) {
		refuse(answer, "invalid_client")

		return
	}

	token := a.signer.NewToken(found.subject, found.application, "")
	delete(token.Claims, "nonce")

	signed, err := token.Sign()
	if err != nil {
		http.Error(answer, err.Error(), http.StatusInternalServerError)

		return
	}

	found.refreshToken = rand.Text() + rand.Text()

	writeJSON(answer, map[string]any{
		"access_token": rand.Text(), "token_type": "Bearer", "expires_in": 3600,
		"refresh_token": found.refreshToken, "id_token": signed,
	})
}

// revoke answers to `POST /auth/revoke`. As Apple, it says 200 for a token that is not good any more.
func (a *AppleGrants) revoke(answer http.ResponseWriter, request *http.Request) {
	token := readForm(answer, request, "token")

	a.mutex.Lock()

	found := a.find(func(one *AppleGrant) bool { return token != "" && one.refreshToken == token })
	if found != nil {
		found.calls++
	}

	if !found.usesASilence() {
		defer a.mutex.Unlock()

		a.end(answer, request, found)

		return
	}

	a.mutex.Unlock()
	<-request.Context().Done()
}

// end ends the whole agreement of this person with the application, so its other tokens too.
func (a *AppleGrants) end(answer http.ResponseWriter, request *http.Request, found *AppleGrant) {
	if found == nil {
		return
	}

	if !found.accepts(request) {
		refuse(answer, "invalid_client")

		return
	}

	for _, one := range a.all {
		if one.subject == found.subject && one.application == found.application {
			one.isRevoked = true
		}
	}
}

// find gives nothing for a code or a token that Apple never gave.
func (a *AppleGrants) find(isRight func(*AppleGrant) bool) *AppleGrant {
	at := slices.IndexFunc(a.all, isRight)
	if at < 0 {
		return nil
	}

	return a.all[at]
}

func (g *AppleGrant) usesASilence() bool {
	if g == nil || g.silences == 0 {
		return false
	}

	g.silences--

	return true
}

// accepts checks who asks, and keeps the reason of a refusal for the check.
func (g *AppleGrant) accepts(request *http.Request) bool {
	err := g.all.Team.checkSecret(request.PostForm.Get("client_secret"), g.application)
	if client := request.PostForm.Get("client_id"); client != g.application {
		err = errors.Join(err, fmt.Errorf("the client_id is %q, expected %q", client, g.application))
	}

	if err != nil {
		g.refusals = append(g.refusals, fmt.Errorf("the address %s of Apple refused: %w", request.URL.Path, err))
	}

	return err == nil
}

// readForm gives one field, and nothing when the body is not a form.
func readForm(answer http.ResponseWriter, request *http.Request, field string) string {
	request.Body = http.MaxBytesReader(answer, request.Body, formLimit)
	if err := request.ParseForm(); err != nil {
		return ""
	}

	return request.PostForm.Get(field)
}

func refuse(answer http.ResponseWriter, reason string) {
	answer.Header().Set("Content-Type", "application/json")
	answer.WriteHeader(http.StatusBadRequest)
	writeJSON(answer, map[string]string{"error": reason})
}
