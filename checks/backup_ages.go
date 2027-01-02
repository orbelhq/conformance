package checks

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/orbelhq/conformance/program"
)

const day = 24 * time.Hour

func backupAges() []Check {
	return []Check{
		{Says: "erases after a backup the copies that are older than 30 days",
			Rules: []string{"G11"}, Step: 13, Run: onMigratedSQLite(erasesCopiesAfter30Days)},
		{Says: "erases after a backup the copies that are older than `BACKUP_DAYS`",
			Rules: []string{"G11"}, Step: 13, Run: onMigratedSQLite(erasesCopiesAfterBackupDays)},
		{Says: "erases no copy when the backup fails",
			Rules: []string{"G11"}, Step: 13, Run: onMigratedSQLite(keepsOldCopiesAfterAFailure)},
		{Says: "makes no backup when `BACKUP_DAYS` or `BACKUP_STORE` is wrong",
			Rules: []string{"G11", "L9"}, Step: 13, Run: onMigratedSQLite(refusesWrongBackupSettings)},
	}
}

func onMigratedSQLite(run func(context.Context, project) error) func(context.Context, Witness) error {
	return onSQLiteProject(func(ctx context.Context, own project) error {
		if err := own.succeeds(ctx, program.Migrate); err != nil {
			return err
		}

		return run(ctx, own)
	})
}

func erasesCopiesAfter30Days(ctx context.Context, own project) error {
	return own.erasesCopiesAfter(ctx, 30*day)
}

func erasesCopiesAfterBackupDays(ctx context.Context, own project) error {
	own.settings["BACKUP_DAYS"] = "2"

	return own.erasesCopiesAfter(ctx, 2*day)
}

func (p project) erasesCopiesAfter(ctx context.Context, limit time.Duration) error {
	tooOld, tooOldErr := p.addOldCopy(limit + day)
	kept, keptErr := p.addOldCopy(limit - day)

	if err := errors.Join(tooOldErr, keptErr, p.succeeds(ctx, program.Backup)); err != nil {
		return err
	}

	copies, err := p.copies()
	if err != nil || len(copies) != 2 || slices.Contains(copies, tooOld) || !slices.Contains(copies, kept) {
		err = errors.Join(err, fmt.Errorf("the backups are %q, expected %s and the new one", copies, kept))
	}

	return err
}

// keepsOldCopiesAfterAFailure puts something else in the place of the database.
func keepsOldCopiesAfterAFailure(ctx context.Context, own project) error {
	old, err := own.addOldCopy(31 * day)
	if err != nil {
		return err
	}

	err = errors.Join(
		own.deleteSQLite(),
		os.WriteFile(filepath.Join(own.program.Directory, databaseFile), []byte("This is not a database."), 0o600),
		own.refuses(ctx, "backup.failed", program.Backup),
	)

	copies, readErr := own.copies()
	if !slices.Contains(copies, old) {
		err = errors.Join(err, fmt.Errorf("the backups are %q, and %s is gone", copies, old))
	}

	return errors.Join(err, readErr)
}

func refusesWrongBackupSettings(ctx context.Context, own project) error {
	return checkEach(map[string]program.Settings{
		"BACKUP_DAYS": {"BACKUP_DAYS": misplacedValue}, "BACKUP_STORE": {"BACKUP_STORE": misplacedValue},
	}, func(wrong program.Settings) error {
		changed := own
		changed.settings = maps.Clone(own.settings)
		maps.Copy(changed.settings, wrong)

		name := slices.Collect(maps.Keys(wrong))[0]

		return errors.Join(changed.refuses(ctx, name, program.Backup), own.hasCopies(0))
	})
}

// addOldCopy adds a file that looks like a backup of this age, by its name and by its date.
func (p project) addOldCopy(age time.Duration) (string, error) {
	moment := time.Now().UTC().Add(-age)
	name := "app-" + moment.Format("20060102-150405") + ".db"
	path := filepath.Join(p.program.Directory, backupFolder, name)

	return name, errors.Join(
		os.MkdirAll(filepath.Dir(path), 0o700),
		os.WriteFile(path, []byte("an old copy"), 0o600),
		os.Chtimes(path, moment, moment),
	)
}

func (p project) copies() ([]string, error) {
	return fs.Glob(os.DirFS(filepath.Join(p.program.Directory, backupFolder)), "*.db")
}

func (p project) hasCopies(count int) error {
	copies, err := p.copies()
	if err == nil && len(copies) != count {
		err = fmt.Errorf("the backups are %q, expected %d", copies, count)
	}

	return err
}
