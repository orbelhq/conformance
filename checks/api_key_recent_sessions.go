package checks

import (
	"context"
	"errors"
	"maps"
	"net/http"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/program"
)

// asksForARecentSession runs a file of the witness that moves the start of every session one minute back. No session is
// older than the place where the core keeps them, so this place moves first, to the day before.
func asksForARecentSession(ctx context.Context, own project, database *databases.Database) error {
	maps.Copy(own.settings, apiKeySettings())

	if err := errors.Join(
		own.succeeds(ctx, program.Migrate),
		own.runSQLFile(ctx, database, "ages/session-store.sql"),
	); err != nil {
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
		server.ageSessions(ctx, database, 9),
		seller.requestKey(ctx, keyName).Is(http.StatusCreated),
		seller.closeProfile(ctx).Is(http.StatusNoContent),
		server.ageSessions(ctx, database, 1),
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

func (s apiKeyServer) ageSessions(ctx context.Context, database *databases.Database, minutes int) error {
	for range minutes {
		if err := s.runSQLFile(ctx, database, "ages/session-starts.sql"); err != nil {
			return err
		}
	}

	return nil
}
