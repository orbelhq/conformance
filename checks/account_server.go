package checks

import (
	"context"

	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/program"
)

const (
	memberEmail   = "member@example.com"
	teammateEmail = "teammate@example.com"
	managerEmail  = "manager@example.com"
)

// accountServer is a running server of the witness `accounts`.
type accountServer struct {
	projectServer
}

// onAccountWitness gives a check the witness `accounts` instead of the first one.
func onAccountWitness(run func(context.Context, Witness) error) func(context.Context, Witness) error {
	return onWitnessIn("accounts", run)
}

// onAccountServer gives a check its own server with accounts, on a new SQLite file.
func onAccountServer(
	settings program.Settings,
	run func(context.Context, accountServer) error,
) func(context.Context, Witness) error {
	return onAccountWitness(onSQLiteProject(withAccountServer(settings, run)))
}

func withAccountServer(
	settings program.Settings,
	run func(context.Context, accountServer) error,
) func(context.Context, project) error {
	return func(ctx context.Context, own project) error {
		own.settings["ENCRYPTION_KEY"] = encryptionKey("a")

		return own.withServer(ctx, settings, func(ctx context.Context, server projectServer) error {
			return run(ctx, accountServer{server})
		})
	}
}

func onEachDatabaseWithAccounts(check Check, run func(context.Context, project) error) []Check {
	return eachOn(onAccountWitness, onEachDatabase(check, run))
}

// withMember gives a check a signed in user whom every guard refuses.
func withMember(run func(context.Context, accountServer, user) error) func(context.Context, accountServer) error {
	return func(ctx context.Context, server accountServer) error {
		member, err := server.createSignedInUser(ctx, memberEmail, program.CreateMember)
		if err != nil {
			return err
		}

		return run(ctx, server, member)
	}
}

// createSignedInUser creates a user from the terminal, and signs in.
func (s accountServer) createSignedInUser(ctx context.Context, email string, command program.Command) (user, error) {
	if err := s.succeeds(ctx, command); err != nil {
		return user{}, err
	}

	return user{client: s.client, email: email, password: program.UserPassword}.openSession(ctx)
}

// userWithWrongPassword is somebody who does not know the password of this email.
func (s accountServer) userWithWrongPassword(email string) user {
	return user{client: s.client, email: email, password: wrongPassword}
}

// expireSessions runs the file of the witness that moves the end of every session to the day before.
func (s accountServer) expireSessions(ctx context.Context, database *databases.Database) error {
	return s.runSQLFile(ctx, database, "expiry/sessions.sql")
}

// onPostgreSQLAccountServer gives a check a server with accounts, and the database that it uses.
func onPostgreSQLAccountServer(
	run func(context.Context, accountServer, *databases.Database) error,
) func(context.Context, Witness) error {
	return onAccountWitness(
		onPostgreSQLProject(func(ctx context.Context, own project, database *databases.Database) error {
			return withAccountServer(nil, func(ctx context.Context, server accountServer) error {
				return run(ctx, server, database)
			})(ctx, own)
		}),
	)
}
