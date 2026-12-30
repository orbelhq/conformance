package checks

import (
	"context"
	"fmt"
	"time"

	"github.com/orbelhq/conformance/program"
)

const (
	// startLimit is for a backup that is due when the program starts.
	startLimit = 20 * time.Second
	// timeAfterBackup would show a program that makes a backup each minute.
	timeAfterBackup = 70 * time.Second
	// timeBeforeBackup leaves a slow program the time to start and to see that no backup is due.
	timeBeforeBackup = 40 * time.Second
	// timeWithoutBackup ends before the backup is due.
	timeWithoutBackup = 15 * time.Second
	// nextBackupLimit accepts a program that only looks once a minute.
	nextBackupLimit = 100 * time.Second
)

func dailyBackups() []Check {
	return []Check{
		{Says: "makes a daily backup at once when the last one is older than 24 hours, once, and stays on",
			Rules: []string{"G11"}, Step: 13, Run: onMigratedSQLite(backsUpAtOnce)},
		{Says: "waits for the last backup to be 24 hours old, then makes the next one",
			Rules: []string{"G11"}, Step: 13, Run: onMigratedSQLite(waitsUntilDue)},
	}
}

func backsUpAtOnce(ctx context.Context, own project) error {
	if _, err := own.addOldCopy(day + time.Hour); err != nil {
		return err
	}

	return own.whileRuns(ctx, program.BackupDaily, func(running *program.Server) error {
		err := askWithin(ctx, startLimit, func() error { return own.hasCopies(2) })
		if err != nil {
			return err
		}

		if code, err := running.WaitForExit(ctx, timeAfterBackup); err == nil {
			return fmt.Errorf("the command ended with the code %d after its first backup", code)
		}

		return own.hasCopies(2)
	})
}

func waitsUntilDue(ctx context.Context, own project) error {
	if _, err := own.addOldCopy(day - timeBeforeBackup); err != nil {
		return err
	}

	return own.whileRuns(ctx, program.BackupDaily, func(running *program.Server) error {
		if code, err := running.WaitForExit(ctx, timeWithoutBackup); err == nil {
			return fmt.Errorf("the command ended with the code %d before the backup was due", code)
		}

		if err := own.hasCopies(1); err != nil {
			return err
		}

		return askWithin(ctx, nextBackupLimit, func() error { return own.hasCopies(2) })
	})
}
