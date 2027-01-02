package checks

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/program"
)

// databaseFile is where a project keeps its SQLite database.
const databaseFile = "app.db"

// sessionStarts is the file of a witness that makes the start of every session one minute older.
const sessionStarts = "ages/session-starts.sql"

// project is a copy of the witness that a check can change, with an empty database for it alone.
type project struct {
	program  program.Program
	settings program.Settings
	// original is the witness that the copy comes from. It also holds the other projects of its folder.
	original program.Program
}

// onSQLiteProject gives a check its own project, on a SQLite file.
func onSQLiteProject(run func(context.Context, project) error) func(context.Context, Witness) error {
	return func(ctx context.Context, witness Witness) error {
		return onProjectCopy(ctx, witness, func(ctx context.Context, own project) error {
			address, err := program.EmptySQLite(own.program.Directory, databaseFile)
			if err != nil {
				return err
			}

			own.settings["DATABASE_URL"] = address

			return run(ctx, own)
		})
	}
}

// onProjectWithDatabase gives a check its own project, on this database.
func onProjectWithDatabase(
	configuration databases.Configuration,
	run func(context.Context, project) error,
) func(context.Context, Witness) error {
	return onProjectAndDatabase(configuration, func(ctx context.Context, own project, _ *databases.Database) error {
		return run(ctx, own)
	})
}

// onPostgreSQLProject gives a check its own project, and the PostgreSQL database that it uses.
func onPostgreSQLProject(
	run func(context.Context, project, *databases.Database) error,
) func(context.Context, Witness) error {
	return onProjectAndDatabase(databases.PostgreSQL(postgreSQL), run)
}

// onProjectAndDatabase gives a check its own project, and the database that it uses.
func onProjectAndDatabase(
	configuration databases.Configuration,
	run func(context.Context, project, *databases.Database) error,
) func(context.Context, Witness) error {
	return onDatabase(configuration, func(ctx context.Context, witness Witness, database *databases.Database) error {
		return onProjectCopy(ctx, witness, func(ctx context.Context, own project) error {
			own.settings["DATABASE_URL"] = database.Address()

			return run(ctx, own, database)
		})
	})
}

// projectServer is a running server of a project.
type projectServer struct {
	project

	process *program.Server
	client  api.Client
}

// withServer starts the server of a project, with these settings too.
func (p project) withServer(
	ctx context.Context, settings program.Settings, run func(context.Context, projectServer) error,
) error {
	maps.Copy(p.settings, settings)

	return onServer(p.settings, func(ctx context.Context, process *program.Server) error {
		return run(ctx, projectServer{p, process, api.Client{Address: process.Address}})
	})(ctx, Witness{Program: p.program})
}

// onProjectServer starts the server of a project.
func onProjectServer(run func(context.Context, api.Client) error) func(context.Context, project) error {
	return func(ctx context.Context, own project) error {
		return own.withServer(ctx, nil, func(ctx context.Context, server projectServer) error {
			return run(ctx, server.client)
		})
	}
}

// onEachDatabase makes three checks of one: with a project on SQLite, on PostgreSQL and on MySQL.
func onEachDatabase(check Check, run func(context.Context, project) error) []Check {
	return check.onDatabases(
		onSQLiteProject(run),
		onProjectWithDatabase(databases.PostgreSQL(postgreSQL), run),
		onProjectWithDatabase(databases.MySQL(mySQL), run),
	)
}

// onDatabases makes three checks of one, and names the database of each.
func (c Check) onDatabases(onSQLite, onPostgreSQL, onMySQL func(context.Context, Witness) error) []Check {
	first, second, third := c, c, c
	first.Says, first.Run = c.Says+", on SQLite", onSQLite
	second.Says, second.Run = c.Says+", on PostgreSQL", onPostgreSQL
	third.Says, third.Run = c.Says+", on MySQL", onMySQL
	second.HasTwinOnSQLite, third.HasTwinOnSQLite = true, true

	return []Check{first, second, third}
}

func onProjectCopy(ctx context.Context, witness Witness, run func(context.Context, project) error) error {
	folder, err := os.MkdirTemp("", "conformance-")
	if err != nil {
		return err
	}

	copied, err := witness.Program.Copy(folder)
	if err == nil {
		err = run(ctx, project{copied, program.Settings{}, witness.Program})
	}

	return errors.Join(err, os.RemoveAll(folder))
}

// otherVersion copies another version of the witness beside this one, for the same database.
func (p project) otherVersion(folder string) (project, error) {
	version, other := p, p.original
	other.Directory = filepath.Join(other.Directory, folder)

	copied, err := other.Copy(filepath.Join(filepath.Dir(p.program.Directory), folder))
	version.program = copied

	return version, err
}

func (p project) migrations() string {
	return filepath.Join(p.program.Directory, "migrations")
}

// runSQLFile runs a file of SQL of the witness on this database.
func (p project) runSQLFile(ctx context.Context, database *databases.Database, name string) error {
	sql, err := fs.ReadFile(os.DirFS(p.program.Directory), name)
	if err != nil {
		return err
	}

	_, err = database.Run(ctx, string(sql))

	return err
}

// age runs a file of SQL that makes some rows one minute older, as many times as there are minutes.
func (p project) age(ctx context.Context, database *databases.Database, file string, minutes int) error {
	for range minutes {
		if err := p.runSQLFile(ctx, database, file); err != nil {
			return err
		}
	}

	return nil
}

// ageSessionStore creates the tables, then moves the place of the sessions to the day before: no session can be older.
func (p project) ageSessionStore(ctx context.Context, database *databases.Database) error {
	return errors.Join(p.succeeds(ctx, program.Migrate), p.runSQLFile(ctx, database, "ages/session-store.sql"))
}

// databaseContent gives all that the SQLite database holds. Its last changes are in a file next to it.
func (p project) databaseContent() (string, error) {
	folder := os.DirFS(p.program.Directory)

	files, err := fs.Glob(folder, databaseFile+"*")
	if err != nil {
		return "", err
	}

	stored := ""

	for _, file := range files {
		content, err := fs.ReadFile(folder, file)
		if err != nil {
			return "", err
		}

		stored += string(content)
	}

	return stored, nil
}

// deleteSQLite deletes the database, and the files that SQLite keeps beside it.
func (p project) deleteSQLite() error {
	files, err := filepath.Glob(filepath.Join(p.program.Directory, databaseFile+"*"))
	for _, file := range files {
		err = errors.Join(err, os.Remove(file))
	}

	return err
}

// whileWorkerRuns starts the worker of the project for the time of a check.
func (p project) whileWorkerRuns(ctx context.Context, run func() error) error {
	return p.whileRuns(ctx, program.Work, func(*program.Server) error { return run() })
}

// whileRuns starts a command that does not end by itself, for the time of a check.
func (p project) whileRuns(ctx context.Context, command program.Command, run func(*program.Server) error) error {
	started, err := p.program.StartCommand(ctx, p.settings, command)
	if err != nil {
		return err
	}

	err = run(started)
	if err != nil {
		err = fmt.Errorf("%w; the command said: %s", err, started.Output.Excerpt())
	}

	return errors.Join(err, started.Kill())
}

func (p project) succeeds(ctx context.Context, command program.Command) error {
	result, err := p.program.Run(ctx, p.settings, command)
	if err == nil && result.Code != 0 {
		err = fmt.Errorf("the program ended with the code %d: %.800s", result.Code, result.Text)
	}

	return err
}

func (p project) refuses(ctx context.Context, says string, command program.Command) error {
	result, err := p.program.Run(ctx, p.settings, command)
	if err != nil {
		return err
	}

	if result.Code == 0 {
		return fmt.Errorf("the program ended with the code 0, as if all was well: %.800s", result.Text)
	}

	if !strings.Contains(result.Text, says) {
		return fmt.Errorf("the refusal does not say %q: %.800s", says, result.Text)
	}

	return nil
}

// moveMigrationsTo moves the migrations to the folder of one database.
func (p project) moveMigrationsTo(database string) error {
	moved := p.migrations() + "-moved"
	if err := os.Rename(p.migrations(), moved); err != nil {
		return err
	}

	if err := os.Mkdir(p.migrations(), 0o700); err != nil {
		return err
	}

	return os.Rename(moved, filepath.Join(p.migrations(), database))
}
