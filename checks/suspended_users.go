package checks

import (
	"context"
	"errors"
	"net/http"

	"github.com/orbelhq/conformance/api"
)

func (s *sharedProviders) linksOfSuspendedUsers() []Check {
	return s.onEachDatabase(
		Check{Says: "opens nothing with the linked accounts of a suspended user, and keeps them for the return of this user",
			Rules: []string{"J51"}, Step: 11},
		keepsLinksOfASuspendedUser,
	)
}

func keepsLinksOfASuspendedUser(ctx context.Context, server serverWithProviders) error {
	google, apple := server.onGoogle("ada"), server.onApple("ada")

	teammate, err := server.addIdentifiedUser(ctx, teammateEmail)
	member, memberErr := server.member().openSession(ctx)

	if err = errors.Join(
		err, memberErr, server.link(ctx, teammate.user, google).Is(http.StatusCreated),
		server.link(ctx, teammate.user, apple).Is(http.StatusCreated),
		member.askTo(ctx, "suspend", teammate.id, "").Is(http.StatusNoContent), teammate.isSignedOut(ctx),
		isSuspended(server.signInAs(ctx, google)), isSuspended(server.signInAs(ctx, apple)),
		member.askTo(ctx, "resume", teammate.id, "").Is(http.StatusNoContent), teammate.isSignedOut(ctx),
	); err != nil {
		return err
	}

	again, err := server.openSessionAs(ctx, google)

	return errors.Join(
		err, server.signInAs(ctx, apple).Is(http.StatusCreated),
		again.hasLinks(ctx, "apple", "google"), again.hasSessions(ctx, 2),
	)
}

func isSuspended(answer api.Answer) error {
	return answer.RefusesWith(http.StatusConflict, "user_suspended")
}
