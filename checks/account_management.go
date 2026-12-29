package checks

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/orbelhq/conformance/program"
)

const (
	notes   = "/v1/notes"
	members = "/v1/members"

	teamRole = `{"role":"team"}`
)

func accountManagement() []Check {
	return slices.Concat(
		[]Check{
			{Says: "answers 401 without a session, 403 without the role, and 404 for what belongs to somebody else", Rules: []string{"J38", "H25"}, Step: 6, Run: onAccountServer(nil, withManagedAccount(checksEachCaller))},
			{Says: "gives and removes a role at once", Rules: []string{"J38"}, Step: 6, Run: onAccountServer(nil, withManagedAccount(changesARole))},
			{Says: "erases an account, whose identifier names nobody any more", Rules: []string{"J37"}, Step: 6, Run: onAccountServer(nil, withManagedAccount(erasesAnAccount))},
			{Says: "creates an account that no password opens", Rules: []string{"J38"}, Step: 6, Run: onAccountServer(nil, withManagedAccount(createsAnAccount))},
		},
		onEachDatabase(
			Check{Says: "ends every session of a suspended account, and refuses it until it is resumed", Rules: []string{"J37", "D6"}, Step: 6},
			startAccountServer(nil, withManagedAccount(suspendsAnAccount)),
		),
	)
}

// managedAccount is a server with an administrator, who has the role `team`, and a member, who has none.
type managedAccount struct {
	accountServer

	administrator   user
	administratorID string
	member          user
	memberID        string
	// memberNote is the address of a note that the member wrote.
	memberNote string
}

func withManagedAccount(run func(context.Context, managedAccount) error) func(context.Context, accountServer) error {
	return withMember(func(ctx context.Context, server accountServer, member user) error {
		administrator, err := server.createUser(ctx, administratorEmail, program.CreateAdministrator)
		if err != nil {
			return err
		}

		_, administratorID, err := administrator.createNote(ctx)
		if err != nil {
			return err
		}

		note, memberID, err := member.createNote(ctx)
		if err != nil {
			return err
		}

		return run(ctx, managedAccount{server, administrator, administratorID, member, memberID, note})
	})
}

// manage sends a request of the administrator about the account of the member, such as `/suspensions`.
func (m managedAccount) manage(ctx context.Context, action, body string) error {
	return m.administrator.send(ctx, http.MethodPost, members+"/"+m.memberID+action, body).Is(http.StatusNoContent)
}

func withEmail(email string) string {
	return "{" + field("email", email) + "}"
}

func checksEachCaller(ctx context.Context, server managedAccount) error {
	falseToken := user{client: server.client, token: "not-a-token"}
	newMember := withEmail("new@example.com")

	return errors.Join(
		server.client.Get(ctx, server.memberNote).RefusesWith(http.StatusUnauthorized, "unauthenticated"),
		falseToken.send(ctx, http.MethodGet, server.memberNote, "").RefusesWith(http.StatusUnauthorized, "unauthenticated"),
		server.client.Post(ctx, "/v1/greetings", "").Is(http.StatusNoContent),
		server.member.send(ctx, http.MethodGet, server.memberNote, "").Is(http.StatusOK),
		// A role does not open what belongs to somebody else.
		server.administrator.send(ctx, http.MethodGet, server.memberNote, "").RefusesWith(http.StatusNotFound, "note_not_found"),
		server.client.Post(ctx, members, newMember).RefusesWith(http.StatusUnauthorized, "unauthenticated"),
		server.member.send(ctx, http.MethodPost, members, newMember).RefusesWith(http.StatusForbidden, "forbidden"),
		server.administrator.send(ctx, http.MethodPost, members, newMember).Is(http.StatusCreated),
	)
}

func changesARole(ctx context.Context, server managedAccount) error {
	return errors.Join(
		server.manage(ctx, "/roles", teamRole),
		server.member.send(ctx, http.MethodPost, members, withEmail("first@example.com")).Is(http.StatusCreated),
		server.manage(ctx, "/role-removals", teamRole),
		server.member.send(ctx, http.MethodPost, members, withEmail("second@example.com")).RefusesWith(http.StatusForbidden, "forbidden"),
	)
}

func suspendsAnAccount(ctx context.Context, server managedAccount) error {
	suspended := errors.Join(
		server.manage(ctx, "/suspensions", ""),
		server.member.isSignedOut(ctx),
		server.member.signIn(ctx).RefusesWith(http.StatusForbidden, "account_suspended"),
		// Only who knows the password learns that the account is suspended.
		server.userWithWrongPassword(memberEmail).cannotSignIn(ctx),
	)

	resumed := server.manage(ctx, "/resumptions", "")
	_, err := server.member.signInAgain(ctx)

	// The sessions of before stay closed.
	return errors.Join(suspended, resumed, err, server.member.isSignedOut(ctx))
}

func erasesAnAccount(ctx context.Context, server managedAccount) error {
	return errors.Join(
		server.manage(ctx, "/erasures", ""),
		server.member.isSignedOut(ctx),
		server.member.cannotSignIn(ctx),
		server.administrator.send(ctx, http.MethodPost, members+"/"+server.memberID+"/suspensions", "").Refuses(http.StatusNotFound),
		// The email can serve again.
		server.administrator.send(ctx, http.MethodPost, members, withEmail(memberEmail)).Is(http.StatusCreated),
	)
}

func createsAnAccount(ctx context.Context, server managedAccount) error {
	const email = "new@example.com"

	created := server.administrator.send(ctx, http.MethodPost, members, withEmail(email)).Is(http.StatusCreated)
	again := server.administrator.send(ctx, http.MethodPost, members, withEmail(email)).Refuses(http.StatusConflict)

	empty := user{client: server.client, email: email}.signIn(ctx)
	if empty.Status != http.StatusUnauthorized && empty.Status != http.StatusUnprocessableEntity {
		return errors.Join(created, again, empty.Wrong("the status is %d for an empty password, expected 401 or 422", empty.Status))
	}

	return errors.Join(created, again, server.userWithWrongPassword(email).cannotSignIn(ctx))
}
