package checks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/program"
)

// pageSize is the one of SQLite. The first page says that the file is a database.
const pageSize = 4096

func backups() []Check {
	return slices.Concat(
		[]Check{
			{Says: "brings back a SQLite database from its backup, once it is destroyed",
				Rules: []string{"G5", "L3"}, Step: 4, Run: onBackedUpSQLite(restoresADestroyedDatabase)},
			{Says: "never restores over a database that is there",
				Rules: []string{"G6", "L7"}, Step: 4, Run: onBackedUpSQLite(neverRestoresOverADatabase)},
			{Says: "refuses to restore a backup that is damaged, and writes nothing",
				Rules: []string{"G6", "L7"}, Step: 4, Run: onBackedUpSQLite(refusesADamagedCopy)},
			{Says: "shows the backups that it can restore",
				Rules: []string{"G6"}, Step: 4, Run: onBackedUpSQLite(showsItsBackups)},
			{Says: "refuses to restore a backup that does not exist",
				Rules: []string{"G6", "L7"}, Step: 4, Run: onBackedUpSQLite(refusesAnUnknownBackup)},
			{Says: "says in the logs that a backup failed, and ends with an error",
				Rules: []string{"G5"}, Step: 4, Run: onSQLiteProject(logsAFailedBackup)},
			{Says: "does not show the password of the database when PostgreSQL refuses the backup",
				Rules: []string{"G5"}, Step: 4,
				Run: onProjectWithDatabase(databases.PostgreSQL(postgreSQL), hidesAWrongPassword)},
			{Says: "does not show the password of the database when MySQL refuses the backup",
				Rules: []string{"G5"}, Step: 4, Run: onProjectWithDatabase(databases.MySQL(mySQL), hidesAWrongPassword)},
		},
		onEachDatabase(
			Check{Says: "says in the logs that a backup is done, without the password of the database",
				Rules: []string{"G5"}, Step: 4},
			logsADoneBackup,
		),
	)
}

func restoresADestroyedDatabase(ctx context.Context, own backedUpProject) error {
	return errors.Join(own.deleteSQLite(), own.succeeds(ctx, program.RestoreSQLite), own.isBack(ctx))
}

// neverRestoresOverADatabase changes the database after the backup: a restore would lose this change.
func neverRestoresOverADatabase(ctx context.Context, own backedUpProject) error {
	later := ""

	err := own.withServer(ctx, nil, func(ctx context.Context, server projectServer) error {
		address, _, err := register(ctx, server.client)
		later = address

		return err
	})
	if err != nil {
		return err
	}

	return errors.Join(
		own.refuses(ctx, databaseFile, program.RestoreSQLite),
		own.withServer(ctx, nil, func(ctx context.Context, server projectServer) error {
			return server.client.Get(ctx, later).Is(http.StatusOK)
		}),
	)
}

// refusesADamagedCopy puts the whole copy back each time: it could not come back if the damaged one had written
// something.
func refusesADamagedCopy(ctx context.Context, own backedUpProject) error {
	whole, err := own.files.ReadFile(sqliteBackupPath)
	if err != nil || len(whole) <= pageSize {
		return errors.Join(err, fmt.Errorf("the backup has %d bytes", len(whole)))
	}

	return checkEach(map[string]string{
		"without its end":          string(whole[:len(whole)/2]),
		"with only its first page": string(whole[:pageSize]) + strings.Repeat("x", len(whole)-pageSize),
	}, func(damaged string) error {
		return errors.Join(
			own.deleteSQLite(),
			own.files.WriteFile(sqliteBackupPath, []byte(damaged), 0o600),
			own.refuses(ctx, program.SQLiteBackup, program.RestoreSQLite),
			own.files.WriteFile(sqliteBackupPath, whole, 0o600),
			own.succeeds(ctx, program.RestoreSQLite),
			own.isBack(ctx),
		)
	})
}

func logsADoneBackup(ctx context.Context, own project) error {
	address, err := url.Parse(own.settings["DATABASE_URL"])
	if err = errors.Join(err, own.succeeds(ctx, program.Migrate)); err != nil {
		return err
	}

	result, err := own.program.Run(ctx, own.settings, program.Backup)
	if err != nil {
		return err
	}

	password, hasPassword := address.User.Password()
	if hasPassword && strings.Contains(result.Text, password) {
		return errors.New("the backup shows the password of the database")
	}

	if result.Code != 0 {
		return fmt.Errorf("the backup ended with the code %d: %.800s", result.Code, result.Text)
	}

	return holdsEvent(result, "backup.done", "info")
}

// hidesAWrongPassword gives a password that the database refuses.
func hidesAWrongPassword(ctx context.Context, own project) error {
	address, err := url.Parse(own.settings["DATABASE_URL"])
	if err = errors.Join(err, own.succeeds(ctx, program.Migrate)); err != nil {
		return err
	}

	address.User = url.UserPassword(address.User.Username(), databasePassword)
	own.settings["DATABASE_URL"] = address.String()

	result, err := own.program.Run(ctx, own.settings, program.Backup)
	if err == nil && (result.Code == 0 || strings.Contains(result.Text, databasePassword)) {
		err = fmt.Errorf("the backup shows the password, or ends well, code %d: %.800s", result.Code, result.Text)
	}

	return err
}

// logsAFailedBackup puts a file where the folder of the backups must be.
func logsAFailedBackup(ctx context.Context, own project) error {
	err := errors.Join(
		own.succeeds(ctx, program.Migrate),
		os.WriteFile(filepath.Join(own.program.Directory, backupFolder), nil, 0o600),
	)
	if err != nil {
		return err
	}

	result, err := own.program.Run(ctx, own.settings, program.Backup)
	if err == nil && result.Code == 0 {
		err = fmt.Errorf("the backup ended with the code 0, as if all was well: %.800s", result.Text)
	}

	return errors.Join(err, holdsEvent(result, "backup.failed", "error"))
}

// holdsEvent looks for an event in what a command wrote. A command also writes for the person who runs it.
func holdsEvent(result program.Result, event, level string) error {
	for text := range strings.Lines(result.Text) {
		var line program.Line
		if json.Unmarshal([]byte(text), &line) == nil && line.Is(event, level) {
			return nil
		}
	}

	return fmt.Errorf("no line of the logs says %s at the level %s: %.800s", event, level, result.Text)
}

// showsItsBackups makes a second backup, which keeps the name that the core gives.
func showsItsBackups(ctx context.Context, own backedUpProject) error {
	if err := own.succeeds(ctx, program.Backup); err != nil {
		return err
	}

	copies, err := fs.ReadDir(own.files.FS(), backupFolder)
	if err != nil || len(copies) != 2 {
		return errors.Join(err, fmt.Errorf("the folder of the backups holds %v, expected two files", copies))
	}

	result, err := own.program.Run(ctx, own.settings, program.ShowBackups)
	if err != nil {
		return err
	}

	for _, one := range copies {
		if result.Code != 0 || !strings.Contains(result.Text, one.Name()) {
			return fmt.Errorf("the command does not show %s, code %d: %.800s", one.Name(), result.Code, result.Text)
		}
	}

	return nil
}

func refusesAnUnknownBackup(ctx context.Context, own backedUpProject) error {
	return errors.Join(
		own.deleteSQLite(),
		own.refuses(ctx, program.UnknownBackup, program.RestoreUnknown),
		own.succeeds(ctx, program.RestoreSQLite),
		own.isBack(ctx),
	)
}
