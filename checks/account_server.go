package checks

import (
	"context"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/program"
)

const (
	administratorEmail = "administrator@example.com"
	memberEmail        = "member@example.com"

	authKey = "a-key-of-the-tests-0123456789abcdef"
)

// accountServer is a running server of the witness `accounts`.
type accountServer struct {
	project

	process *program.Server
	client  api.Client
}

// onAccountWitness gives a check the witness `accounts` instead of the first one.
func onAccountWitness(run func(context.Context, Witness) error) func(context.Context, Witness) error {
	return func(ctx context.Context, witness Witness) error {
		return run(ctx, Witness{Program: program.Program{Directory: filepath.Join(witness.Program.Directory, "accounts")}})
	}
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
		own.settings["AUTH_KEY"] = authKey
		maps.Copy(own.settings, settings)

		return onServer(own.settings, func(ctx context.Context, process *program.Server) error {
			return run(ctx, accountServer{own, process, api.Client{Address: process.Address}})
		})(ctx, Witness{Program: own.program})
	}
}

// onEachDatabaseWithAccounts makes three checks of one: with a server on SQLite, on PostgreSQL and on MySQL.
func onEachDatabaseWithAccounts(check Check, run func(context.Context, project) error) []Check {
	starts := map[string]func(context.Context, Witness) error{
		"SQLite":     onSQLiteProject(run),
		"PostgreSQL": onProjectWithDatabase(databases.PostgreSQL(postgreSQL), run),
		"MySQL":      onProjectWithDatabase(databases.MySQL(mySQL), run),
	}

	all := make([]Check, 0, len(starts))

	for _, name := range []string{"SQLite", "PostgreSQL", "MySQL"} {
		one := check
		one.Says += ", on " + name
		one.Run = onAccountWitness(starts[name])
		all = append(all, one)
	}

	return all
}

// withMember gives a check a signed in user who has no role.
func withMember(run func(context.Context, accountServer, user) error) func(context.Context, accountServer) error {
	return func(ctx context.Context, server accountServer) error {
		member, err := server.createSignedInUser(ctx, memberEmail, program.CreateMember)
		if err != nil {
			return err
		}

		return run(ctx, server, member)
	}
}

// issueTemporaryPassword runs a command of the program, and reads the password that ends a line of its output.
func (s accountServer) issueTemporaryPassword(ctx context.Context, command program.Command) (string, error) {
	result, err := s.program.Run(ctx, s.settings, command)
	if err != nil {
		return "", err
	}

	found := regexp.MustCompile(`(?m): (\S{12,})\r?$`).FindStringSubmatch(result.Text)
	if result.Code != 0 || found == nil {
		return "", fmt.Errorf("no line ends with a temporary password, code %d: %.800s", result.Code, result.Text)
	}

	return found[1], nil
}

// createSignedInUser creates an account, chooses its password, and signs in.
func (s accountServer) createSignedInUser(ctx context.Context, email string, command program.Command) (user, error) {
	password, err := s.issueTemporaryPassword(ctx, command)
	if err != nil {
		return user{}, err
	}

	created := user{client: s.client, email: email, password: password}
	created, err = created.openSession(ctx, field("newPassword", chosenPassword))
	created.password = chosenPassword

	return created, err
}

// userWithWrongPassword is somebody who does not know the password of this email.
func (s accountServer) userWithWrongPassword(email string) user {
	return user{client: s.client, email: email, password: wrongPassword}
}

// moveEndsOneDayEarlier runs a file of the witness, which moves every end of one kind to the day before.
func (s accountServer) moveEndsOneDayEarlier(ctx context.Context, database *databases.Database, file string) error {
	sql, err := fs.ReadFile(os.DirFS(s.program.Directory), "expiry/"+file)
	if err != nil {
		return err
	}

	_, err = database.Run(ctx, string(sql))

	return err
}

// onPostgreSQLAccountServer gives a check a server with accounts, and the database that it uses.
func onPostgreSQLAccountServer(
	run func(context.Context, accountServer, *databases.Database) error,
) func(context.Context, Witness) error {
	return onAccountWitness(
		onDatabase(
			databases.PostgreSQL(postgreSQL),
			func(ctx context.Context, witness Witness, database *databases.Database) error {
				return onProjectCopy(ctx, witness, func(ctx context.Context, own project) error {
					own.settings["DATABASE_URL"] = database.Address()

					return withAccountServer(nil, func(ctx context.Context, server accountServer) error {
						return run(ctx, server, database)
					})(ctx, own)
				})
			},
		),
	)
}
