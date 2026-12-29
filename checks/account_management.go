package checks

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/orbelhq/conformance/databases"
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
			{Says: "answers 401 without a session, 403 without the role, and 404 for what belongs to somebody else",
				Rules: []string{"J38", "H25"}, Step: 6, Run: onAccountServer(nil, withTeam(checksEachCaller))},
			{Says: "gives and removes a role at once",
				Rules: []string{"J38"}, Step: 6, Run: onAccountServer(nil, withTeam(changesARole))},
			{Says: "creates no account twice with `user create`, and gives it a role with `user add-role`",
				Rules: []string{"J39"}, Step: 6, Run: onAccountServer(nil, withMember(addsARole))},
			{Says: "erases an account, whose identifier names nobody any more",
				Rules: []string{"J37"}, Step: 6, Run: onAccountServer(nil, withTeam(erasesAnAccount))},
			{Says: "keeps neither the email nor the password of an erased account",
				Rules: []string{"J37"}, Step: 6, Run: onPostgreSQLAccountServer(keepsNothingOfAnErasedAccount)},
			{Says: "creates an account that no password opens",
				Rules: []string{"J38"}, Step: 6, Run: onAccountServer(nil, withTeam(createsAnAccount))},
		},
		onEachDatabaseWithAccounts(
			Check{Says: "ends every session of a suspended account, and refuses it until it is resumed",
				Rules: []string{"J37", "D6"}, Step: 6},
			withAccountServer(nil, withTeam(suspendsAnAccount)),
		),
	)
}

// serverWithTeam is a server with an administrator, who has the role `team`, and a member, who has none.
type serverWithTeam struct {
	accountServer

	administrator   user
	administratorID string
	member          user
	memberID        string
	// memberNote is the address of a note that the member wrote.
	memberNote string
}

func withTeam(run func(context.Context, serverWithTeam) error) func(context.Context, accountServer) error {
	return withMember(func(ctx context.Context, server accountServer, member user) error {
		administrator, err := server.createSignedInUser(ctx, administratorEmail, program.CreateAdministrator)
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

		return run(ctx, serverWithTeam{server, administrator, administratorID, member, memberID, note})
	})
}

// postAboutMember sends a request of the administrator about the account of the member, such as `/suspensions`.
func (m serverWithTeam) postAboutMember(ctx context.Context, action, body string) error {
	return m.administrator.send(ctx, http.MethodPost, members+"/"+m.memberID+action, body).Is(http.StatusNoContent)
}

func withEmail(email string) string {
	return "{" + field("email", email) + "}"
}

func checksEachCaller(ctx context.Context, server serverWithTeam) error {
	falseToken := user{client: server.client, token: "not-a-token"}
	newMember := withEmail("new@example.com")

	return errors.Join(
		server.client.Get(ctx, server.memberNote).RefusesWith(http.StatusUnauthorized, "unauthenticated"),
		falseToken.send(ctx, http.MethodGet, server.memberNote, "").RefusesWith(http.StatusUnauthorized, "unauthenticated"),
		server.client.Post(ctx, "/v1/greetings", "").Is(http.StatusNoContent),
		server.member.send(ctx, http.MethodGet, server.memberNote, "").Is(http.StatusOK),
		// A role does not open what belongs to somebody else.
		server.administrator.send(ctx, http.MethodGet, server.memberNote, "").
			RefusesWith(http.StatusNotFound, "note_not_found"),
		server.client.Post(ctx, members, newMember).RefusesWith(http.StatusUnauthorized, "unauthenticated"),
		server.member.send(ctx, http.MethodPost, members, newMember).RefusesWith(http.StatusForbidden, "forbidden"),
		server.administrator.send(ctx, http.MethodPost, members, newMember).Is(http.StatusCreated),
	)
}

func changesARole(ctx context.Context, server serverWithTeam) error {
	return errors.Join(
		server.postAboutMember(ctx, "/roles", teamRole),
		server.member.send(ctx, http.MethodPost, members, withEmail("first@example.com")).Is(http.StatusCreated),
		server.postAboutMember(ctx, "/role-removals", teamRole),
		server.member.send(ctx, http.MethodPost, members, withEmail("second@example.com")).
			RefusesWith(http.StatusForbidden, "forbidden"),
	)
}

func addsARole(ctx context.Context, server accountServer, member user) error {
	return errors.Join(
		// The refusal says which command gives a role.
		server.refuses(ctx, "add-role", program.CreateMember),
		member.isSignedIn(ctx),
		member.send(ctx, http.MethodPost, members, withEmail("new@example.com")).
			RefusesWith(http.StatusForbidden, "forbidden"),
		server.succeeds(ctx, program.AddTeamRoleToMember),
		member.send(ctx, http.MethodPost, members, withEmail("new@example.com")).Is(http.StatusCreated),
	)
}

func suspendsAnAccount(ctx context.Context, server serverWithTeam) error {
	suspended := errors.Join(
		server.postAboutMember(ctx, "/suspensions", ""),
		server.member.isSignedOut(ctx),
		server.member.signIn(ctx).RefusesWith(http.StatusForbidden, "account_suspended"),
		// Only who knows the password learns that the account is suspended.
		server.userWithWrongPassword(memberEmail).cannotSignIn(ctx),
	)

	resumed := server.postAboutMember(ctx, "/resumptions", "")
	_, err := server.member.openSession(ctx)

	// The sessions of before stay closed.
	return errors.Join(suspended, resumed, err, server.member.isSignedOut(ctx))
}

func erasesAnAccount(ctx context.Context, server serverWithTeam) error {
	return errors.Join(
		server.postAboutMember(ctx, "/erasures", ""),
		server.member.isSignedOut(ctx),
		server.member.cannotSignIn(ctx),
		server.administrator.send(ctx, http.MethodPost, members+"/"+server.memberID+"/suspensions", "").
			Refuses(http.StatusNotFound),
		// The email can serve again.
		server.administrator.send(ctx, http.MethodPost, members, withEmail(memberEmail)).Is(http.StatusCreated),
	)
}

func keepsNothingOfAnErasedAccount(ctx context.Context, server accountServer, database *databases.Database) error {
	return withTeam(func(ctx context.Context, server serverWithTeam) error {
		const (
			everyRow       = "SELECT database_to_xml(true, false, '')"
			hashedPassword = "$argon2id$"
		)

		before, err := database.Run(ctx, everyRow)
		if err != nil {
			return err
		}

		if !strings.Contains(before, memberEmail) || strings.Count(before, hashedPassword) != 2 {
			return errors.New("the email of the member and two passwords are not in the database before")
		}

		erased := server.postAboutMember(ctx, "/erasures", "")
		after, err := database.Run(ctx, everyRow)

		if strings.Contains(after, memberEmail) || strings.Count(after, hashedPassword) != 1 {
			err = errors.Join(err, errors.New("the database still holds the email or the password of the erased account"))
		}

		return errors.Join(erased, err)
	})(ctx, server)
}

func createsAnAccount(ctx context.Context, server serverWithTeam) error {
	const email = "new@example.com"

	created := server.administrator.send(ctx, http.MethodPost, members, withEmail(email)).Is(http.StatusCreated)
	again := server.administrator.send(ctx, http.MethodPost, members, withEmail(email)).Refuses(http.StatusConflict)

	empty := user{client: server.client, email: email}.signIn(ctx)
	if empty.Status != http.StatusUnauthorized && empty.Status != http.StatusUnprocessableEntity {
		return errors.Join(
			created,
			again,
			empty.Wrong("the status is %d for an empty password, expected 401 or 422", empty.Status),
		)
	}

	return errors.Join(created, again, server.userWithWrongPassword(email).cannotSignIn(ctx))
}
