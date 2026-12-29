package program

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"syscall"
	"time"
)

// preparedStart is a program with its settings and its folder, which holds its database. Its commands share them.
type preparedStart struct {
	program  Program
	folder   string
	settings Settings
}

func (p Program) prepare(ctx context.Context, changes Settings) (preparedStart, error) {
	folder, err := os.MkdirTemp("", "conformance-")
	if err != nil {
		return preparedStart{}, err
	}

	settings, err := p.productionSettings(ctx, folder)
	if err != nil {
		return preparedStart{}, errors.Join(err, os.RemoveAll(folder))
	}

	if p.Database != "" {
		settings["DATABASE_URL"] = p.Database
	}

	maps.Copy(settings, changes)

	return preparedStart{program: p, folder: folder, settings: settings}, nil
}

// prepareAndMigrate prepares a start, and creates its tables.
func (p Program) prepareAndMigrate(ctx context.Context, changes Settings) (preparedStart, error) {
	prepared, err := p.prepare(ctx, changes)
	if err != nil {
		return preparedStart{}, err
	}

	if err := prepared.migrate(ctx); err != nil {
		return preparedStart{}, errors.Join(err, prepared.clean())
	}

	return prepared, nil
}

func (s preparedStart) clean() error {
	return os.RemoveAll(s.folder)
}

func (s preparedStart) migrate(ctx context.Context) error {
	result, err := s.run(ctx, Migrate)
	if err == nil && result.Code != 0 {
		err = fmt.Errorf("`program migrate` ended with the code %d: %.800s", result.Code, result.Text)
	}

	return err
}

func (s preparedStart) run(ctx context.Context, command Command) (Result, error) {
	running, err := s.start(ctx, keptOutput(command))
	if err != nil {
		return Result{}, err
	}

	code, err := running.WaitForExit(ctx, doLimit)

	return Result{Code: code, Text: running.Output.Text()}, errors.Join(err, running.kill())
}

// serve starts the API, and waits until it answers.
func (s preparedStart) serve(ctx context.Context, to commandOutput) (*Server, error) {
	server, err := s.startOrClean(ctx, to)
	if err != nil {
		return nil, err
	}

	if err := server.waitUntilLive(ctx); err != nil {
		return nil, errors.Join(err, server.Kill())
	}

	return server, nil
}

func (s preparedStart) startOrClean(ctx context.Context, to commandOutput) (*Server, error) {
	server, err := s.start(ctx, to)
	if err != nil {
		return nil, errors.Join(err, to.release(), s.clean())
	}

	return server, nil
}

func (s preparedStart) start(ctx context.Context, to commandOutput) (*Server, error) {
	command := s.command(ctx, to)

	if err := command.Start(); err != nil {
		return nil, fmt.Errorf("the program of the witness does not start: %w", err)
	}

	server := &Server{
		Address: "127.0.0.1:" + s.settings["PORT"],
		Metrics: "127.0.0.1:" + s.settings["METRICS_PORT"],
		Output:  to.output,
		folder:  s.folder,
		command: command,
		release: to.release,
		exited:  make(chan struct{}),
	}

	go func() {
		defer close(server.exited)

		server.result = command.Wait()
	}()

	return server, nil
}

// command runs in a group of its own: Kill ends what it started too.
func (s preparedStart) command(ctx context.Context, to commandOutput) *exec.Cmd {
	command := to.command(ctx)
	command.Dir = s.program.Directory
	command.Env = environmentVariables(s.settings)
	command.Stdout, command.Stderr = to.stdout, &to.output.errors
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	command.WaitDelay = time.Second

	return command
}
