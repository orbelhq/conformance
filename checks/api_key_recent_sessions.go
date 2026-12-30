package checks

import (
	"context"
	"errors"
	"maps"
	"net/http"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/databases"
)

func asksForARecentSession(ctx context.Context, own project, database *databases.Database) error {
	maps.Copy(own.settings, apiKeySettings())

	if err := own.ageSessionStore(ctx, database); err != nil {
		return err
	}

	return withAPIKeyServer(nil, func(ctx context.Context, server apiKeyServer) error {
		return refusesAnOlderSession(ctx, server, database)
	})(ctx, own)
}

func refusesAnOlderSession(ctx context.Context, server apiKeyServer, database *databases.Database) error {
	seller, err := server.createKeyOwner(ctx, sellerRole)
	if err != nil {
		return err
	}

	refusals := errors.Join(
		server.age(ctx, database, sessionStarts, 9),
		seller.requestKey(ctx, keyName).Is(http.StatusCreated),
		seller.closeProfile(ctx).Is(http.StatusNoContent),
		server.age(ctx, database, sessionStarts, 1),
		seller.requestKey(ctx, keyName).RefusesWith(http.StatusForbidden, "recent_login_required"),
		seller.closeProfile(ctx).RefusesWith(http.StatusForbidden, "recent_login_required"),
		seller.send(ctx, http.MethodGet, keys, "").Is(http.StatusOK),
	)

	again, err := seller.signInAgain(ctx)

	return errors.Join(
		refusals, err,
		again.requestKey(ctx, keyName).Is(http.StatusCreated),
		again.closeProfile(ctx).Is(http.StatusNoContent),
	)
}

// closeProfile calls the only route written in the witness that asks for a recent sign in.
func (o keyOwner) closeProfile(ctx context.Context) api.Answer {
	return o.send(ctx, http.MethodPost, profile+"/close", "")
}
