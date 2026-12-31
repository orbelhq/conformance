package checks

import (
	"context"
	"errors"
	"net/http"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

func replicas() []Check {
	return []Check{
		{Says: "reads the replica only when the route says it",
			Rules: []string{"D13"}, Step: 4, Run: onSQLiteProject(withSQLiteReplica(nil, readsFromTheReplica))},
		{Says: "reads the main database when there is no replica",
			Rules: []string{"D13"}, Step: 4, Run: readsWithoutAReplica},
		{Says: "refuses to write during a read, in the main database and in its replica",
			Rules: []string{"D2", "D17"}, Step: 4,
			Run: onSQLiteProject(withSQLiteReplica(nil, refusesToWriteInReadsOfBothDatabases))},
		{Says: "reads the sessions from the main database, even on the route of a replica",
			Rules: []string{"D17"}, Step: 6,
			Run: onAccountWitness(onSQLiteProject(withSQLiteReplica(
				program.Settings{"ENCRYPTION_KEY": encryptionKey("a")},
				withAccountServer(nil, withMember(readsTheSessionFromTheMainDatabase)),
			)))},
	}
}

func readsFromTheReplica(ctx context.Context, own project) error {
	return onServer(own.settings, func(ctx context.Context, server *program.Server) error {
		client := api.Client{Address: server.Address}

		address, _, err := register(ctx, client)
		if err != nil {
			return err
		}

		return errors.Join(
			client.Get(ctx, address).Is(http.StatusOK),
			client.Get(ctx, address+"/copies").RefusesWith(http.StatusNotFound, "parcel_not_found"),
		)
	})(ctx, Witness{Program: own.program})
}

func readsWithoutAReplica(ctx context.Context, witness Witness) error {
	address, _, err := register(ctx, witness.API())
	if err != nil {
		return err
	}

	return witness.API().Get(ctx, address+"/copies").Is(http.StatusOK)
}

func refusesToWriteInReadsOfBothDatabases(ctx context.Context, own project) error {
	return onServer(own.settings, func(ctx context.Context, server *program.Server) error {
		client := api.Client{Address: server.Address}

		address, _, err := register(ctx, client)
		if err != nil {
			return err
		}

		return errors.Join(
			refusesToWriteInARead(ctx, Witness{Program: own.program, Server: server}),
			client.Get(ctx, address+"/changing-copies").RefusesWith(http.StatusInternalServerError, "internal"),
		)
	})(ctx, Witness{Program: own.program})
}

// readsTheSessionFromTheMainDatabase asks for a note that the replica does not have. It does not have the session
// either.
func readsTheSessionFromTheMainDatabase(ctx context.Context, _ accountServer, member user) error {
	note, _, err := member.createNote(ctx)
	if err != nil {
		return err
	}

	replicated := func() api.Answer { return member.send(ctx, http.MethodGet, note+"/copies", "") }

	return errors.Join(
		replicated().RefusesWith(http.StatusNotFound, "note_not_found"),
		member.send(ctx, http.MethodDelete, currentSession, "").Is(http.StatusNoContent),
		replicated().RefusesWith(http.StatusUnauthorized, "unauthenticated"),
	)
}
