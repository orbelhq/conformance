package checks

import (
	"context"
	"errors"
	"net/http"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

const (
	notes = "/v1/notes"
	users = "/v1/users"
	// publicGreetings has no guard.
	publicGreetings = "/v1/greetings"
	// teamGreetings has the guard `TeamOnly`.
	teamGreetings = "/v1/team-greetings"
	// teamAdminGreetings has `TeamOnly`, then `AdminOnly`.
	teamAdminGreetings = "/v1/team-admin-greetings"
	// adminTeamGreetings has the same guards in the other order.
	adminTeamGreetings = "/v1/admin-team-greetings"
)

func guards() []Check {
	return []Check{
		{Says: "answers 401 without a session, and 404 for what belongs to somebody else",
			Rules: []string{"H25"}, Step: 6, Run: onAccountServer(nil, withMember(checksEachCaller))},
		{Says: "lets a caller in when every guard of the route says yes",
			Rules: []string{"J53", "H25"}, Step: 6, Run: onAccountServer(nil, withMember(needsEveryGuardToAgree))},
	}
}

func checksEachCaller(ctx context.Context, server accountServer, member user) error {
	admin, err := server.createSignedInUser(ctx, adminEmail, program.CreateAdmin)
	if err != nil {
		return err
	}

	note, _, err := member.createNote(ctx)
	if err != nil {
		return err
	}

	stranger := user{client: server.client, token: "not-a-token"}

	return errors.Join(
		server.client.Get(ctx, note).RefusesWith(http.StatusUnauthorized, "unauthenticated"),
		stranger.send(ctx, http.MethodGet, note, "").RefusesWith(http.StatusUnauthorized, "unauthenticated"),
		server.client.Post(ctx, publicGreetings, "").Is(http.StatusNoContent),
		member.send(ctx, http.MethodGet, note, "").Is(http.StatusOK),
		admin.send(ctx, http.MethodGet, note, "").RefusesWith(http.StatusNotFound, "note_not_found"),
	)
}

func needsEveryGuardToAgree(ctx context.Context, server accountServer, member user) error {
	teammate, err := server.createSignedInUser(ctx, teammateEmail, program.CreateTeammate)
	if err != nil {
		return err
	}

	admin, err := server.createSignedInUser(ctx, adminEmail, program.CreateAdmin)
	if err != nil {
		return err
	}

	return errors.Join(
		server.client.Post(ctx, teamGreetings, "").RefusesWith(http.StatusUnauthorized, "unauthenticated"),
		isForbidden(member.greet(ctx, teamGreetings)),
		isForbidden(member.greet(ctx, teamAdminGreetings)),
		isForbidden(member.greet(ctx, adminTeamGreetings)),
		teammate.greet(ctx, teamGreetings).Is(http.StatusNoContent),
		isForbidden(teammate.greet(ctx, teamAdminGreetings)),
		isForbidden(teammate.greet(ctx, adminTeamGreetings)),
		admin.greet(ctx, teamGreetings).Is(http.StatusNoContent),
		admin.greet(ctx, teamAdminGreetings).Is(http.StatusNoContent),
		admin.greet(ctx, adminTeamGreetings).Is(http.StatusNoContent),
	)
}

func (u user) greet(ctx context.Context, address string) api.Answer {
	return u.send(ctx, http.MethodPost, address, "")
}

func isForbidden(answer api.Answer) error {
	return answer.RefusesWith(http.StatusForbidden, "forbidden")
}
