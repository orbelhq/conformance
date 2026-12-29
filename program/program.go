// Package program starts the witness of a core, and listens to what it says.
package program

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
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
}

// Settings are the environment variables of one start. An empty value takes the setting away.
type Settings map[string]string

// Result is what a command of the program did.
type Result struct {
	Code int
	Text string
}

// Serve starts the API in production, and waits until it answers.
func (p Program) Serve(ctx context.Context, changes Settings) (*Server, error) {
	server, err := p.Launch(ctx, changes)
	if err != nil {
		return nil, err
	}

	if err := server.waitUntilLive(ctx); err != nil {
		return nil, errors.Join(err, server.Kill())
	}

	return server, nil
}

// Launch starts the API and does not wait: it may refuse to start.
func (p Program) Launch(ctx context.Context, changes Settings) (*Server, error) {
	return p.launch(ctx, changes, keptOutput(Serve))
}

// Run runs another command of the program, such as `migrate`, until it ends.
func (p Program) Run(ctx context.Context, changes Settings, command Command) (Result, error) {
	running, err := p.launch(ctx, changes, keptOutput(command))
	if err != nil {
		return Result{}, err
	}

	code, err := running.WaitForExit(ctx, doLimit)

	return Result{Code: code, Text: running.Output.Text()}, errors.Join(err, running.Kill())
}

// Copy gives the same witness in a new folder, that a check can change.
func (p Program) Copy(folder string) (Program, error) {
	copied := filepath.Join(folder, "witness")

	return Program{Directory: copied, Database: p.Database}, os.CopyFS(copied, os.DirFS(p.Directory))
}

func (p Program) launch(ctx context.Context, changes Settings, to commandOutput) (*Server, error) {
	folder, err := os.MkdirTemp("", "conformance-")
	if err != nil {
		return nil, err
	}

	settings, err := productionSettings(ctx, folder)
	if err != nil {
		return nil, err
	}

	if p.Database != "" {
		settings["DATABASE_URL"] = p.Database
	}

	maps.Copy(settings, changes)

	command := p.command(ctx, settings, to)

	if err := command.Start(); err != nil {
		return nil, fmt.Errorf("the program of the witness does not start: %w", err)
	}

	server := &Server{
		Address: "127.0.0.1:" + settings["PORT"],
		Metrics: "127.0.0.1:" + settings["METRICS_PORT"],
		Output:  to.output,
		folder:  folder,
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
func (p Program) command(ctx context.Context, settings Settings, to commandOutput) *exec.Cmd {
	command := to.command(ctx)
	command.Dir = p.Directory
	command.Env = environmentVariables(settings)
	command.Stdout, command.Stderr = to.stdout, &to.output.errors
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	command.WaitDelay = time.Second

	return command
}

// productionSettings gives what a production server needs, and nothing that is optional.
func productionSettings(ctx context.Context, folder string) (Settings, error) {
	port, err := freePort(ctx)
	if err != nil {
		return nil, err
	}

	metricsPort, err := freePort(ctx)
	if err != nil {
		return nil, err
	}

	database, err := EmptySQLite(folder, "app.db")
	if err != nil {
		return nil, err
	}

	return Settings{
		"DATABASE_URL":        database,
		"METRICS_PORT":        metricsPort,
		"PORT":                port,
		"REQUESTS_PER_MINUTE": "1000000",
		"TRUSTED_PROXIES":     "none",
	}, nil
}

// environmentVariables keeps from this machine only what a language needs to run.
func environmentVariables(settings Settings) []string {
	all := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME")}

	for name, value := range settings {
		if value != "" {
			all = append(all, name+"="+value)
		}
	}

	return all
}

func isLive(ctx context.Context, address string) bool {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+address+"/health/live", http.NoBody)
	if err != nil {
		return false
	}

	answer, err := http.DefaultClient.Do(request)
	if err != nil {
		return false
	}

	return answer.Body.Close() == nil && answer.StatusCode < http.StatusMultipleChoices
}
