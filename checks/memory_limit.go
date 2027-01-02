package checks

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/orbelhq/conformance/program"
)

func memoryLimit() []Check {
	return []Check{
		{Says: "reads a memory limit in MB or in GB, and says it in the logs of the server and of the worker",
			Rules: []string{"M1"}, Step: 9, Run: onWitnessInJobs(onSQLiteProject(saysItsMemoryLimits))},
		{Says: "refuses to start with a memory limit that is not written in MB or in GB",
			Rules: []string{"M1"}, Step: 9, Run: refusesWrongMemoryLimits},
		{Says: "writes the memory limit as a number of bytes, or not at all, without MEMORY_LIMIT",
			Rules: []string{"M1"}, Step: 9, Run: onNewSQLiteServer(nil, writesNoEmptyMemoryLimit)},
	}
}

func saysItsMemoryLimits(ctx context.Context, own project) error {
	return errors.Join(
		own.saysItsMemoryLimit(ctx, "256MB", 256*megabyte), own.saysItsMemoryLimit(ctx, "2GB", 2048*megabyte),
	)
}

// saysItsMemoryLimit gives this limit to a server and to a worker, which must say the same one in bytes.
func (p project) saysItsMemoryLimit(ctx context.Context, limit string, bytes float64) error {
	settings := program.Settings{"MEMORY_LIMIT": limit}

	return p.withServer(ctx, settings, func(ctx context.Context, server projectServer) error {
		return server.whileRuns(ctx, program.Work, func(worker *program.Server) error {
			return errors.Join(
				askUntilRight(ctx, func() error { return startsWithMemoryLimit(server.process, bytes) }),
				askUntilRight(ctx, func() error { return startsWithMemoryLimit(worker, bytes) }),
			)
		})
	})
}

func startsWithMemoryLimit(server *program.Server, bytes float64) error {
	started, err := startLine(server)
	if err == nil && started["memory_limit_bytes"] != bytes {
		err = fmt.Errorf("memory_limit_bytes is %v, expected %.0f", started["memory_limit_bytes"], bytes)
	}

	return err
}

func startLine(server *program.Server) (program.Line, error) {
	lines, err := server.Output.Lines()
	if err != nil {
		return nil, err
	}

	first := slices.IndexFunc(lines, func(line program.Line) bool { return line.Is("sys_startup", "info") })
	if first < 0 {
		return nil, errors.New("no line sys_startup at the level info")
	}

	return lines[first], nil
}

func refusesWrongMemoryLimits(ctx context.Context, witness Witness) error {
	return checkEach(map[string]string{
		"no unit":       "256",
		"another unit":  "256Mo",
		"no number":     "MB",
		"below zero":    "-256MB",
		"small letters": "256mb",
		"a space":       "256 MB",
		"a decimal":     "1.5GB",
		"a longer unit": "256MBytes",
		"only words":    misplacedValue,
	}, func(limit string) error {
		return startRefusal{program.Settings{"MEMORY_LIMIT": limit}, []string{"MEMORY_LIMIT"}}.check(ctx, witness)
	})
}

// writesNoEmptyMemoryLimit accepts a number: the machine that runs the check can have a limit of its own.
func writesNoEmptyMemoryLimit(ctx context.Context, server *program.Server) error {
	return askUntilRight(ctx, func() error {
		started, err := startLine(server)
		if err != nil {
			return err
		}

		limit, isThere := started["memory_limit_bytes"]
		if bytes, isNumber := limit.(float64); isThere && (!isNumber || bytes <= 0) {
			return fmt.Errorf("memory_limit_bytes is %v, expected a number of bytes or no field", limit)
		}

		return nil
	})
}
