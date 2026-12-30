package checks

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
		backupsOfEachDatabase(),
		[]Check{
			{Says: "refuses to restore a backup of SQLite with only its first page, and writes nothing",
				Rules: []string{"G6", "L7"}, Step: 4, Run: onBackedUpSQLite(refusesOnlyTheFirstPage)},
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
	)
}

// backupsOfEachDatabase are the same for SQLite, PostgreSQL and MySQL.
func backupsOfEachDatabase() []Check {
	return slices.Concat(
		onEachDatabase(
			Check{Says: "says in the logs that a backup is done, without the password of the database",
				Rules: []string{"G5"}, Step: 4},
			logsADoneBackup,
		),
		onEachBackedUpDatabase(
			Check{Says: "brings back a database from its backup, once it is destroyed",
				Rules: []string{"G5", "L3"}, Step: 4},
			restoresADestroyedDatabase,
		),
		onEachBackedUpDatabase(
			Check{Says: "never restores over a database that is there", Rules: []string{"G6", "L7"}, Step: 4},
			neverRestoresOverADatabase,
		),
		onEachBackedUpDatabase(
			Check{Says: "refuses to restore a backup that lost its end, and writes nothing",
				Rules: []string{"G6", "L7"}, Step: 4},
			refusesACopyWithoutItsEnd,
		),
	)
}

func restoresADestroyedDatabase(ctx context.Context, own backedUpProject) error {
	return errors.Join(own.destroy(ctx), own.succeeds(ctx, own.kind.restore), own.isBack(ctx))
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
		own.refuses(ctx, own.databaseName, own.kind.restore),
		own.withServer(ctx, nil, func(ctx context.Context, server projectServer) error {
			return server.client.Get(ctx, later).Is(http.StatusOK)
		}),
	)
}

func refusesACopyWithoutItsEnd(ctx context.Context, own backedUpProject) error {
	return own.refusesDamage(ctx, func(whole []byte) []byte { return whole[:len(whole)/2] })
}

func refusesOnlyTheFirstPage(ctx context.Context, own backedUpProject) error {
	return own.refusesDamage(ctx, func(whole []byte) []byte {
		return slices.Concat(whole[:pageSize], bytes.Repeat([]byte("x"), len(whole)-pageSize))
	})
}

// refusesDamage puts the whole copy back at the end: it could not come back if the damaged one had written something.
func (p *backedUpProject) refusesDamage(ctx context.Context, damage func([]byte) []byte) error {
	whole, err := p.files.ReadFile(p.kind.copyPath())
	if err != nil || len(whole) <= pageSize {
		return errors.Join(err, fmt.Errorf("the backup has %d bytes", len(whole)))
	}

	return errors.Join(
		p.destroy(ctx),
		p.files.WriteFile(p.kind.copyPath(), damage(whole), 0o600),
		p.refuses(ctx, p.kind.copyName, p.kind.restore),
		p.files.WriteFile(p.kind.copyPath(), whole, 0o600),
		p.succeeds(ctx, p.kind.restore),
		p.isBack(ctx),
	)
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

// showsItsBackups has the same copy twice: a program may show only those that are whole.
func showsItsBackups(ctx context.Context, own backedUpProject) error {
	yesterday, err := own.addOldCopy(day)
	if err != nil {
		return err
	}

	whole, err := own.files.ReadFile(own.kind.copyPath())
	if err == nil {
		err = own.files.WriteFile(backupFolder+"/"+yesterday, whole, 0o600)
	}

	return errors.Join(err, own.showsBackups(ctx, program.SQLiteBackup, yesterday))
}

func (p *backedUpProject) showsBackups(ctx context.Context, names ...string) error {
	result, err := p.program.Run(ctx, p.settings, program.ShowBackups)
	if err != nil {
		return err
	}

	for _, name := range names {
		if result.Code != 0 || !strings.Contains(result.Text, name) {
			return fmt.Errorf("the command does not show %s, code %d: %.800s", name, result.Code, result.Text)
		}
	}

	return nil
}

func refusesAnUnknownBackup(ctx context.Context, own backedUpProject) error {
	return errors.Join(
		own.deleteSQLite(),
		own.refuses(ctx, program.OtherBackup, program.RestoreOther),
		own.succeeds(ctx, program.RestoreSQLite),
		own.isBack(ctx),
	)
}
