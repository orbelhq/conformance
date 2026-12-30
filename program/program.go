// Package program starts the witness of a core, and listens to what it says.
package program

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"
)

const (
	startLimit = 20 * time.Second
	doLimit    = time.Minute
	pause      = 50 * time.Millisecond
)

// Program is the witness of a core: a directory that holds an executable file named `program`.
type Program struct {
	Directory string
	// Database is the address that every server shares. Without one, each server has its own SQLite file.
	Database string
	ports    *freePorts
}

// New gives the witness in this directory. The database is empty when each server has its own.
func New(directory, database string) (Program, error) {
	ports, err := newFreePorts()

	return Program{Directory: directory, Database: database, ports: ports}, err
}

// Result is what a command of the program did.
type Result struct {
	Code int
	Text string
}

// Serve creates the tables with `migrate`, starts the API in production, and waits until it answers.
func (p Program) Serve(ctx context.Context, changes Settings) (*Server, error) {
	prepared, err := p.prepareAndMigrate(ctx, changes)
	if err != nil {
		return nil, err
	}

	return prepared.serve(ctx, keptOutput(Serve))
}

// ServeWithoutMigrating starts the API on the database as it is, and waits until it answers.
func (p Program) ServeWithoutMigrating(ctx context.Context, changes Settings) (*Server, error) {
	return p.serveCommand(ctx, changes, Serve)
}

// ServeWithWorker is the same, and the program also does the background work.
func (p Program) ServeWithWorker(ctx context.Context, changes Settings) (*Server, error) {
	return p.serveCommand(ctx, changes, ServeWithWorker)
}

func (p Program) serveCommand(ctx context.Context, changes Settings, command Command) (*Server, error) {
	prepared, err := p.prepare(ctx, changes)
	if err != nil {
		return nil, err
	}

	return prepared.serve(ctx, keptOutput(command))
}

// Launch starts the API and does not wait: it may refuse to start. It creates no table.
func (p Program) Launch(ctx context.Context, changes Settings) (*Server, error) {
	prepared, err := p.prepare(ctx, changes)
	if err != nil {
		return nil, err
	}

	return prepared.startOrClean(ctx, keptOutput(Serve))
}

// StartCommand starts a command that runs until it is stopped, such as the worker, on the database as it is. It does
// not wait. Only the metrics of the worker have an address.
func (p Program) StartCommand(ctx context.Context, changes Settings, command Command) (*Server, error) {
	prepared, err := p.prepare(ctx, changes)
	if err != nil {
		return nil, err
	}

	started, err := prepared.startOrClean(ctx, keptOutput(command))
	if err != nil {
		return nil, err
	}

	started.Address, started.Metrics = "", "127.0.0.1:"+prepared.settings["METRICS_WORKER_PORT"]

	return started, nil
}

// Run runs another command of the program, such as `migrate`, until it ends.
func (p Program) Run(ctx context.Context, changes Settings, command Command) (Result, error) {
	prepared, err := p.prepare(ctx, changes)
	if err != nil {
		return Result{}, err
	}

	result, err := prepared.run(ctx, command)

	return result, errors.Join(err, prepared.clean())
}

// Copy gives the same witness in a new folder, that a check can change.
func (p Program) Copy(folder string) (Program, error) {
	copied := p
	copied.Directory = filepath.Join(folder, "witness")

	return copied, os.CopyFS(copied.Directory, os.DirFS(p.Directory))
}
