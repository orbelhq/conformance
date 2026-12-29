package checks

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/program"
)

// databaseFile is where a project keeps its SQLite database.
const databaseFile = "app.db"

// project is a copy of the witness that a check can change, with an empty database for it alone.
type project struct {
	program  program.Program
	settings program.Settings
}

// onFile gives a check its own project, on a SQLite file.
func onFile(run func(context.Context, project) error) func(context.Context, Bench) error {
	return func(ctx context.Context, bench Bench) error {
		return onCopy(ctx, bench, func(ctx context.Context, own project) error {
			address, err := program.EmptySQLite(own.program.Directory, databaseFile)
			if err != nil {
				return err
			}

			own.settings["DATABASE_URL"] = address

			return run(ctx, own)
		})
	}
}

// onAddressOf gives a check its own project, on this database.
func onAddressOf(recipe databases.Recipe, run func(context.Context, project) error) func(context.Context, Bench) error {
	return onDatabase(recipe, func(ctx context.Context, bench Bench, database *databases.Database) error {
		return onCopy(ctx, bench, func(ctx context.Context, own project) error {
			own.settings["DATABASE_URL"] = database.Address()

			return run(ctx, own)
		})
	})
}

func onCopy(ctx context.Context, bench Bench, run func(context.Context, project) error) error {
	folder, err := os.MkdirTemp("", "conformance-")
	if err != nil {
		return err
	}

	copied, err := bench.Program.Copy(folder)
	if err == nil {
		err = run(ctx, project{copied, program.Settings{}})
	}

	return errors.Join(err, os.RemoveAll(folder))
}

func (p project) migrations() string {
	return filepath.Join(p.program.Directory, "migrations")
}

func (p project) write(name, sql string) error {
	return os.WriteFile(filepath.Join(p.migrations(), name), []byte(sql), 0o600)
}

func (p project) does(ctx context.Context, word program.Word) error {
	result, err := p.program.Do(ctx, p.settings, word)
	if err == nil && result.Code != 0 {
		err = fmt.Errorf("the program ended with the code %d: %.800s", result.Code, result.Text)
	}

	return err
}

func (p project) refuses(ctx context.Context, says string, word program.Word) error {
	result, err := p.program.Do(ctx, p.settings, word)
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

// keepOnly moves the migrations to the folder of one database.
func (p project) keepOnly(database string) error {
	moved := p.migrations() + "-moved"
	if err := os.Rename(p.migrations(), moved); err != nil {
		return err
	}

	if err := os.Mkdir(p.migrations(), 0o700); err != nil {
		return err
	}

	return os.Rename(moved, filepath.Join(p.migrations(), database))
}
