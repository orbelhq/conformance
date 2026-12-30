package checks

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

const (
	keys = "/v1/api-keys"
	// profile accepts an API key.
	profile = "/v1/profiles/current"
	// privateProfile gives the same answer, and accepts only a session.
	privateProfile = "/v1/private-profiles/current"
	// managerGreetings accepts an API key, and has the guard `ManagerOnly`.
	managerGreetings = "/v1/manager-greetings"

	// keyName is the name of the keys whose name does not matter.
	keyName = "Till of the shop"

	sellerRole  = "seller"
	managerRole = "manager"
)

// apiKeyServer is a running server of the witness `api-keys`.
type apiKeyServer struct {
	projectServer
}

// keyOwner is a signed in user who creates API keys.
type keyOwner struct {
	user

	id string
}

// newAPIKey is the only answer that shows a key.
type newAPIKey struct {
	ID        string    `json:"id"`
	Key       string    `json:"key"`
	Name      string    `json:"name"`
	ExpiresAt time.Time `json:"expiresAt"`
}

func apiKeySettings() program.Settings {
	return program.Settings{"API_KEY_PREFIX": "acme", "ENCRYPTION_KEY": encryptionKey("k")}
}

func onAPIKeyWitness(run func(context.Context, Witness) error) func(context.Context, Witness) error {
	return onWitnessIn("api-keys", run)
}

func withAPIKeyServer(
	settings program.Settings,
	run func(context.Context, apiKeyServer) error,
) func(context.Context, project) error {
	return func(ctx context.Context, own project) error {
		maps.Copy(own.settings, apiKeySettings())

		return own.withServer(ctx, settings, func(ctx context.Context, server projectServer) error {
			return run(ctx, apiKeyServer{server})
		})
	}
}

// onAPIKeyServer gives a check its own server on a new SQLite file.
func onAPIKeyServer(
	settings program.Settings,
	run func(context.Context, apiKeyServer) error,
) func(context.Context, Witness) error {
	return onAPIKeyWitness(onSQLiteProject(withAPIKeyServer(settings, run)))
}

func onEachDatabaseWithAPIKeys(check Check, run func(context.Context, apiKeyServer) error) []Check {
	return eachOn(onAPIKeyWitness, onEachDatabase(check, withAPIKeyServer(nil, run)))
}

// createKeyOwner creates a user with this role, and signs in.
func (s apiKeyServer) createKeyOwner(ctx context.Context, role string) (keyOwner, error) {
	var created struct {
		ID string `json:"id"`
	}

	err := s.client.Post(ctx, users, "{"+field("role", role)+"}").Read(http.StatusCreated, &created)
	if err != nil {
		return keyOwner{}, err
	}

	return keyOwner{user{client: s.client}, created.ID}.signInAgain(ctx)
}

// createSellerWithKey gives a new user, and one of its keys.
func (s apiKeyServer) createSellerWithKey(ctx context.Context) (keyOwner, newAPIKey, error) {
	seller, err := s.createKeyOwner(ctx, sellerRole)
	if err != nil {
		return keyOwner{}, newAPIKey{}, err
	}

	key, err := seller.createKey(ctx, keyName)

	return seller, key, err
}

func (o keyOwner) signInAgain(ctx context.Context) (keyOwner, error) {
	signedIn, err := o.withTokenOf(o.client.Post(ctx, sessions, "{"+field("userId", o.id)+"}"))

	return keyOwner{signedIn, o.id}, err
}

// requestKey asks for a key with this name, and with more fields when they are given.
func (o keyOwner) requestKey(ctx context.Context, name string, more ...string) api.Answer {
	body := field("name", name)
	for _, one := range more {
		body += "," + one
	}

	return o.send(ctx, http.MethodPost, keys, "{"+body+"}")
}

func (o keyOwner) createKey(ctx context.Context, name string, more ...string) (newAPIKey, error) {
	var created newAPIKey

	answer := o.requestKey(ctx, name, more...)

	err := errors.Join(
		answer.Read(http.StatusCreated, &created),
		answer.CheckHeader("Location", keys+"/"+created.ID),
	)
	if err == nil && created.Name != name {
		err = answer.Wrong("the name is not %q", name)
	}

	return created, err
}

// opensProfileWith checks that a session or a key opens the profile of this user.
func (o keyOwner) opensProfileWith(ctx context.Context, token string) error {
	var shown struct {
		ID string `json:"id"`
	}

	answer := o.sendWith(ctx, token, http.MethodGet, profile)

	err := answer.Read(http.StatusOK, &shown)
	if err == nil && shown.ID != o.id {
		err = answer.Wrong("the caller is not the user %q", o.id)
	}

	return err
}

func (o keyOwner) isRefusedWith(ctx context.Context, token string) error {
	return isUnauthenticated(o.sendWith(ctx, token, http.MethodGet, profile))
}

// sendWith asks as a program does, with a key instead of the session.
func (o keyOwner) sendWith(ctx context.Context, token, method, path string) api.Answer {
	return user{client: o.client, token: token}.send(ctx, method, path, "")
}

func (o keyOwner) changeRole(ctx context.Context, role string) error {
	return o.client.Post(ctx, users+"/"+o.id+"/change-role", "{"+field("role", role)+"}").Is(http.StatusNoContent)
}

func (o keyOwner) endSessions(ctx context.Context) error {
	return errors.Join(
		o.send(ctx, http.MethodPost, users+"/"+o.id+"/end-sessions", "").Is(http.StatusNoContent),
		o.isSignedOut(ctx),
	)
}
