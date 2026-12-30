package checks

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/databases"
)

const passkeysPerUser = 20

// passkeyOwners checks who adds a passkey, who removes it, and what erases it.
func passkeyOwners() []Check {
	return slices.Concat(
		onEachDatabaseWithPasskeys(
			Check{Says: "keeps 20 passkeys for a user, even when more arrive together",
				Rules: []string{"J48"}, Step: 11},
			keepsTwentyPasskeys,
		),
		onEachDatabaseWithPasskeys(
			Check{Says: "gives a passkey to one account, even when two ask for it together", Rules: []string{"J48"}, Step: 11},
			givesAPasskeyToOneAccount,
		),
		[]Check{
			{Says: "shows the passkeys of a user, and removes one for its owner, and for nobody else",
				Rules: []string{"J48"}, Step: 11, Run: onPasskeyServer(removesAPasskey)},
			{Says: "opens no session of another user when a passkey names this user",
				Rules: []string{"J46", "J48"}, Step: 11, Run: onPasskeyServer(opensNoSessionOfAnotherUser)},
			{Says: "shows, adds and removes a passkey for nobody who is not signed in",
				Rules: []string{"J48"}, Step: 11, Run: onPasskeyServer(changesNoPasskeyForAStranger)},
			{Says: "erases the passkeys of a user who changes the password, or who forgot it and chooses another one",
				Rules: []string{"J32"}, Step: 11, Run: onPasskeyServer(whileCodesLeave(erasesPasskeysWithThePassword))},
			{Says: "refuses a passkey that nobody added, or that has the ID of another one, and creates no account",
				Rules: []string{"J46", "J48"}, Step: 11, Run: onPasskeyServer(refusesUnknownPasskeys)},
			{Says: "adds and removes a passkey with a sign in of less than 10 minutes",
				Rules: []string{"J30"}, Step: 11, Run: onPasskeyWitness(onPostgreSQLProject(asksForARecentSignInForPasskeys))},
		},
	)
}

// keepsTwentyPasskeys has room for 5 more when 12 arrive together.
func keepsTwentyPasskeys(ctx context.Context, server authServer) error {
	const room, together = 5, 12

	member, passkey, err := server.addPasskey(ctx)
	if err = errors.Join(err, member.fillsPasskeys(ctx, passkeysPerUser-room-1)); err != nil {
		return err
	}

	answers, err := member.addPasskeysAtOnce(ctx, together)
	if err != nil {
		return err
	}

	added, err := countOf(answers, http.StatusCreated, http.StatusConflict, http.StatusServiceUnavailable)
	if err == nil && added > room {
		err = fmt.Errorf("the user has room for %d passkeys, and added %d", room, added)
	}

	return errors.Join(
		err, member.fillsPasskeys(ctx, room-added), member.addsNoOtherPasskey(ctx),
		server.signInWithPasskey(ctx, passkey).Is(http.StatusCreated),
	)
}

// addPasskeysAtOnce has every request before the first passkey leaves.
func (u user) addPasskeysAtOnce(ctx context.Context, count int) ([]api.Answer, error) {
	sends := make(chan func() api.Answer, count)

	for range count {
		request, ceremony, err := u.prepareNewPasskey(ctx)
		if err != nil {
			return nil, err
		}

		sends <- func() api.Answer { return u.createPasskey(ctx, request, ceremony) }
	}

	return atOnce(count, func() api.Answer { return (<-sends)() }), nil
}

// fillsPasskeys adds passkeys one by one.
func (u user) fillsPasskeys(ctx context.Context, missing int) error {
	var failures []error

	for range missing {
		_, err := u.addPasskey(ctx)
		failures = append(failures, err)
	}

	return errors.Join(failures...)
}

// addsNoOtherPasskey accepts the refusal of the request, or of the passkey.
func (u user) addsNoOtherPasskey(ctx context.Context) error {
	answer := u.askForNewPasskey(ctx)
	if answer.Is(http.StatusCreated) == nil {
		_, answer = u.addChangedPasskey(ctx, unchanged)
	}

	return answer.RefusesWith(http.StatusConflict, "too_many_passkeys")
}

// passkeyView is one passkey, as its user sees it.
type passkeyView struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (u user) onlyPasskey(ctx context.Context) (passkeyView, error) {
	listed, err := listOf[passkeyView](ctx, u, passkeys)
	if err != nil {
		return passkeyView{}, err
	}

	if len(listed) != 1 || listed[0].ID == "" || listed[0].Name != nameOfPasskey {
		return passkeyView{}, fmt.Errorf("the passkeys of a user who has one are %+v", listed)
	}

	return listed[0], nil
}

func (u user) removePasskey(ctx context.Context, id string) api.Answer {
	return u.send(ctx, http.MethodDelete, passkeys+"/"+id, "")
}

func removesAPasskey(ctx context.Context, server authServer) error {
	member, passkey, err := server.addPasskey(ctx)
	teammate, teammateErr := server.addTeammateWithPasskey(ctx)
	shown, listErr := member.onlyPasskey(ctx)
	other, otherErr := teammate.onlyPasskey(ctx)

	if err = errors.Join(err, teammateErr, listErr, otherErr); err != nil {
		return err
	}

	return errors.Join(
		member.removePasskey(ctx, other.ID).Refuses(http.StatusNotFound),
		teammate.removePasskey(ctx, shown.ID).Refuses(http.StatusNotFound),
		server.signInWithPasskey(ctx, passkey).Is(http.StatusCreated),
		member.removePasskey(ctx, shown.ID).Is(http.StatusNoContent),
		isWrongPasskey(server.signInWithPasskey(ctx, passkey)),
	)
}

func erasesPasskeysWithThePassword(ctx context.Context, server authServer) error {
	member, first, err := server.addPasskey(ctx)
	err = errors.Join(err, member.chooseReplacementPassword(ctx).Is(http.StatusNoContent))
	member, signInErr := server.userWithPassword(memberEmail, replacementPassword).openSession(ctx)

	if err = errors.Join(err, signInErr); err != nil {
		return err
	}

	second, err := member.addPasskey(ctx)
	if err != nil {
		return err
	}

	return errors.Join(
		isWrongPasskey(server.signInWithPasskey(ctx, first)),
		server.resetForgottenPassword(ctx), isWrongPasskey(server.signInWithPasskey(ctx, second)),
	)
}

func asksForARecentSignInForPasskeys(ctx context.Context, own project, database *databases.Database) error {
	maps.Copy(own.settings, passkeySettings())

	if err := own.migrateWithOldSessionStore(ctx, database); err != nil {
		return err
	}

	return withAuthServer(passkeySettings(), func(ctx context.Context, server authServer) error {
		member, passkey, err := server.addPasskey(ctx)
		shown, listErr := member.onlyPasskey(ctx)

		if err = errors.Join(err, listErr, server.age(ctx, database, sessionStarts, 9)); err != nil {
			return err
		}

		_, err = member.addPasskey(ctx)
		request, ceremony, requestErr := member.prepareNewPasskey(ctx)

		return errors.Join(
			err, requestErr, server.age(ctx, database, sessionStarts, 1),
			needsARecentSignIn(member.askForNewPasskey(ctx)),
			needsARecentSignIn(member.createPasskey(ctx, request, ceremony)),
			needsARecentSignIn(member.removePasskey(ctx, shown.ID)),
			server.signInWithPasskey(ctx, passkey).Is(http.StatusCreated),
		)
	})(ctx, own)
}

func changesNoPasskeyForAStranger(ctx context.Context, server authServer) error {
	member, _, err := server.addPasskey(ctx)
	shown, listErr := member.onlyPasskey(ctx)
	request, ceremony, requestErr := member.prepareNewPasskey(ctx)

	if err = errors.Join(err, listErr, requestErr); err != nil {
		return err
	}

	nobody := user{client: server.client, token: "not-a-token"}

	return errors.Join(checkEach(map[string]api.Answer{
		"the request":  nobody.askForNewPasskey(ctx),
		"the addition": nobody.createPasskey(ctx, request, ceremony),
		"the removal":  nobody.removePasskey(ctx, shown.ID),
		"the list":     nobody.send(ctx, http.MethodGet, passkeys, ""),
	}, func(answer api.Answer) error {
		return answer.RefusesWith(http.StatusUnauthorized, "unauthenticated")
	}), member.createPasskey(ctx, request, ceremony).Is(http.StatusCreated))
}
