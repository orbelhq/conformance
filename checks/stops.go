package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

const (
	noticeTime = 5 * time.Second
	endTime    = 25 * time.Second
)

func stops() []Check {
	return []Check{
		{Says: "gives 5 seconds of notice before it stops, then ends what it started",
			Rules: []string{"P11", "Y9"}, Step: 3, Run: onServer(nil, stopsWithNotice)},
		{Says: "stops without notice on the machine of a developer",
			Rules: []string{"P11"}, Step: 3, Run: onServer(program.Settings{"ENVIRONMENT": "local"}, stopsAtOnce)},
		{Says: "logs that it starts, and that it stops",
			Rules: []string{"O12"}, Step: 6, Run: onServer(program.Settings{"ENVIRONMENT": "local"}, logsItsStartAndItsStop)},
	}
}

func stopsWithNotice(ctx context.Context, server *program.Server) error {
	client := api.Client{Address: server.Address}

	if err := isReady(ctx, client); err != nil {
		return fmt.Errorf("before the stop: %w", err)
	}

	if err := server.AskToStop(); err != nil {
		return err
	}

	time.Sleep(time.Second)

	if err := errors.Join(
		client.Get(ctx, "/health/ready").Is(http.StatusServiceUnavailable),
		client.Post(ctx, visits, visitBody()).Is(http.StatusCreated),
	); err != nil {
		return fmt.Errorf("one second after the order: %w", err)
	}

	// It starts during the notice, and ends after it.
	time.Sleep(2 * time.Second)

	last := client.Get(ctx, pauses+"5")
	if err := last.Is(http.StatusOK); err != nil {
		return fmt.Errorf("the request that was running: %w", err)
	}

	return endsBackgroundWork(ctx, server, last)
}

// isReady accepts every success: the rules do not say which one.
func isReady(ctx context.Context, client api.Client) error {
	ready := client.Get(ctx, "/health/ready")
	if ready.Failure() == nil && ready.Status >= http.StatusMultipleChoices {
		return ready.Wrong("the status is %d, expected a success", ready.Status)
	}

	return ready.Failure()
}

func endsBackgroundWork(ctx context.Context, server *program.Server, last api.Answer) error {
	code, err := server.WaitForExit(ctx, noticeTime+endTime)
	if err != nil {
		return err
	}

	if code != 0 {
		return fmt.Errorf("the program ended with the code %d", code)
	}

	if _, err := server.Output.WaitForRequestLines(ctx, last.RequestID); err != nil {
		return fmt.Errorf("the logs were not emptied: %w", err)
	}

	return nil
}

func stopsAtOnce(ctx context.Context, server *program.Server) error {
	if err := server.AskToStop(); err != nil {
		return err
	}

	code, err := server.WaitForExit(ctx, noticeTime-time.Second)
	if err == nil && code != 0 {
		return fmt.Errorf("the program ended with the code %d", code)
	}

	return err
}

func logsItsStartAndItsStop(ctx context.Context, server *program.Server) error {
	return errors.Join(
		stopsAtOnce(ctx, server),
		wrote(server, "sys_startup", "info"),
		wrote(server, "sys_shutdown", "info"),
	)
}

// wrote looks for a line of the logs with this event, at this level.
func wrote(server *program.Server, event, level string) error {
	lines, err := server.Output.Lines()
	if err != nil {
		return err
	}

	if !slices.ContainsFunc(lines, func(line program.Line) bool {
		return line.Is(event, level)
	}) {
		return fmt.Errorf("no line %s at the level %s", event, level)
	}

	return nil
}
