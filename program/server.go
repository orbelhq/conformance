package program

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"syscall"
	"time"
)

// Server is a witness that runs.
type Server struct {
	// Address is the host and the port of the API.
	Address string
	// Metrics is the host and the port that only the inside of a network reaches.
	Metrics string
	// Output is everything that the program wrote.
	Output *Output

	folder  string
	command *exec.Cmd
	release func() error
	exited  chan struct{}
	// result is how the program ended, and leftover why something that it started may still run.
	result   error
	leftover error
}

// Folder is where this server keeps its database. Kill deletes it.
func (s *Server) Folder() string {
	return s.folder
}

// AskToStop sends the order that a host sends before it takes a server away.
func (s *Server) AskToStop() error {
	return s.command.Process.Signal(syscall.SIGTERM)
}

// Freeze stops the program and everything that it started, where they are, until they wake up.
func (s *Server) Freeze() error {
	return syscall.Kill(-s.command.Process.Pid, syscall.SIGSTOP)
}

// WakeUp lets a frozen program go on.
func (s *Server) WakeUp() error {
	return syscall.Kill(-s.command.Process.Pid, syscall.SIGCONT)
}

// WaitForExit gives the exit code of the program, once it ended. A refusal to start is an answer, not an error.
func (s *Server) WaitForExit(ctx context.Context, limit time.Duration) (int, error) {
	select {
	case <-s.exited:
		if _, isRefusal := errors.AsType[*exec.ExitError](s.result); isRefusal {
			return s.command.ProcessState.ExitCode(), nil
		}

		return 0, s.result
	case <-time.After(limit):
		return 0, fmt.Errorf("the program still runs after %s", limit)
	case <-ctx.Done():
		return 0, fmt.Errorf("the program still runs, and the time of the check is over: %w", ctx.Err())
	}
}

// Kill ends the program and everything that it started, at once, then deletes its folder.
func (s *Server) Kill() error {
	return errors.Join(s.kill(), os.RemoveAll(s.folder))
}

// waitForEnd also ends what the program leaves behind it, before the system gives its number to another program.
func (s *Server) waitForEnd() {
	defer close(s.exited)

	s.result = s.command.Wait()
	s.leftover = s.killGroup()
}

func (s *Server) kill() error {
	var err error

	select {
	case <-s.exited:
	default:
		err = s.killGroup()
	}

	<-s.exited

	return errors.Join(err, s.leftover, s.release())
}

func (s *Server) killGroup() error {
	err := syscall.Kill(-s.command.Process.Pid, syscall.SIGKILL)
	if errors.Is(err, syscall.ESRCH) {
		err = nil
	}

	return err
}

func (s *Server) waitUntilLive(ctx context.Context) error {
	limit := time.After(startLimit)

	for {
		select {
		case <-s.exited:
			return fmt.Errorf("the server stopped at the start, %s: %s", s.command.ProcessState, s.Output.Excerpt())
		case <-limit:
			return fmt.Errorf("no answer on /health/live after %s: %s", startLimit, s.Output.Excerpt())
		case <-ctx.Done():
			return fmt.Errorf("no answer on /health/live, and the time of the check is over: %w", ctx.Err())
		case <-time.After(pause):
		}

		if isLive(ctx, s.Address) {
			return nil
		}
	}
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
