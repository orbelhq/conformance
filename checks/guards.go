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
	// teamGreetings has the guard `TeamOnly`.
	teamGreetings = "/v1/team-greetings"
	// teamManagerGreetings has `TeamOnly`, then `ManagerOnly`.
	teamManagerGreetings = "/v1/team-manager-greetings"
	// managerTeamGreetings has the same guards in the other order.
	managerTeamGreetings = "/v1/manager-team-greetings"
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
	manager, err := server.createSignedInUser(ctx, managerEmail, program.CreateManager)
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
		server.client.Post(ctx, "/v1/greetings", "").Is(http.StatusNoContent),
		member.send(ctx, http.MethodGet, note, "").Is(http.StatusOK),
		manager.send(ctx, http.MethodGet, note, "").RefusesWith(http.StatusNotFound, "note_not_found"),
	)
}

func needsEveryGuardToAgree(ctx context.Context, server accountServer, member user) error {
	teammate, err := server.createSignedInUser(ctx, teammateEmail, program.CreateTeammate)
	if err != nil {
		return err
	}

	manager, err := server.createSignedInUser(ctx, managerEmail, program.CreateManager)
	if err != nil {
		return err
	}

	return errors.Join(
		server.client.Post(ctx, teamGreetings, "").RefusesWith(http.StatusUnauthorized, "unauthenticated"),
		isForbidden(member.greet(ctx, teamGreetings)),
		isForbidden(member.greet(ctx, teamManagerGreetings)),
		isForbidden(member.greet(ctx, managerTeamGreetings)),
		teammate.greet(ctx, teamGreetings).Is(http.StatusNoContent),
		isForbidden(teammate.greet(ctx, teamManagerGreetings)),
		isForbidden(teammate.greet(ctx, managerTeamGreetings)),
		manager.greet(ctx, teamGreetings).Is(http.StatusNoContent),
		manager.greet(ctx, teamManagerGreetings).Is(http.StatusNoContent),
		manager.greet(ctx, managerTeamGreetings).Is(http.StatusNoContent),
	)
}

func (u user) greet(ctx context.Context, address string) api.Answer {
	return u.send(ctx, http.MethodPost, address, "")
}

func isForbidden(answer api.Answer) error {
	return answer.RefusesWith(http.StatusForbidden, "forbidden")
}
