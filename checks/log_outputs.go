package checks

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

// enoughLines fill a pipe that nobody reads, and what a server may keep in front of it.
const enoughLines = 600

func logOutputs() []Check {
	return []Check{
		{Says: "writes no log file", Rules: []string{"O2"}, Step: 3, Run: writesNoLogFile},
		{Says: "writes from info up without a setting",
			Rules: []string{"O15"}, Step: 3, Run: writesLevels("", "info", "warn", "error")},
		{Says: "writes debug when it is asked",
			Rules: []string{"O15"}, Step: 3, Run: writesLevels("debug", "debug", "info", "warn", "error")},
		{Says: "writes warn and error, whatever the setting",
			Rules: []string{"O15"}, Step: 3, Run: writesLevels("error", "warn", "error")},
		{Says: "answers when nobody reads its logs", Rules: []string{"O14"}, Step: 3, Run: answersInto(program.Blocked)},
		{Says: "answers when the reader of its logs left", Rules: []string{"O14"}, Step: 3, Run: answersInto(program.Closed)},
		{Says: "answers when the disk of its logs is full", Rules: []string{"O14"}, Step: 3, Run: answersInto(program.Full)},
	}
}

func writesNoLogFile(ctx context.Context, witness Witness) error {
	answer := witness.API().Get(ctx, countries+"FR")
	if _, err := witness.Server.Output.WaitForRequestLines(ctx, answer.RequestID); err != nil {
		return err
	}

	return errors.Join(
		lacksRequestID(os.DirFS(witness.Program.Directory), answer.RequestID),
		lacksRequestID(os.DirFS(witness.Server.Folder()), answer.RequestID),
	)
}

func lacksRequestID(folder fs.FS, request string) error {
	return fs.WalkDir(folder, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return err
		}

		content, err := fs.ReadFile(folder, path)
		if err == nil && strings.Contains(string(content), request) {
			return fmt.Errorf("the request is in the file %s", path)
		}

		return err
	})
}

func writesLevels(setting string, expected ...string) func(context.Context, Witness) error {
	return onServer(program.Settings{"LOG_LEVEL": setting}, func(ctx context.Context, server *program.Server) error {
		client := api.Client{Address: server.Address}

		answer := client.Post(ctx, remarks, `{"text":"hello"}`)
		if err := answer.Is(http.StatusNoContent); err != nil {
			return err
		}

		// A failure is written at every level: once it is there, the lines of the first request are there too.
		failure := client.Get(ctx, unwritable)
		if _, err := server.Output.WaitForRequestLines(ctx, failure.RequestID); err != nil {
			return err
		}

		lines, err := server.Output.Lines()
		if err != nil {
			return err
		}

		var found []string

		for _, line := range lines {
			if level, isRemark := strings.CutPrefix(fmt.Sprint(line["event.name"]), "remark."); isRemark &&
				line["request_id"] == answer.RequestID {
				found = append(found, level)
			}
		}

		if !slices.Equal(found, expected) {
			return fmt.Errorf("the levels are %q, expected %q", found, expected)
		}

		return nil
	})
}

func answersInto(broken program.BrokenOutput) func(context.Context, Witness) error {
	return func(ctx context.Context, witness Witness) error {
		server, err := witness.Program.ServeInto(ctx, broken)
		if err != nil {
			return err
		}

		return errors.Join(answersQuickly(ctx, api.Client{Address: server.Address}), server.Kill())
	}
}

func answersQuickly(ctx context.Context, client api.Client) error {
	for number := range enoughLines {
		limited, cancel := context.WithTimeout(ctx, 2*time.Second)
		// A long address makes a long line.
		answer := client.Get(limited, countries+strings.Repeat("a", 900))
		err := answer.Is(http.StatusUnprocessableEntity)

		cancel()

		if err != nil {
			return fmt.Errorf("request %d: %w", number+1, err)
		}
	}

	return nil
}
