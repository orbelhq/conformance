package checks

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"strings"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

const (
	backupFolder = "backups"
	backupCopy   = backupFolder + "/copy"
	// pageSize is the one of SQLite. The first page says that the file is a database.
	pageSize = 4096
)

func backups() []Check {
	return []Check{
		{Says: "brings back a SQLite database from its backup, once it is destroyed",
			Rules: []string{"G5", "L3"}, Step: 4, Run: onSQLiteProject(restoresADestroyedDatabase)},
		{Says: "never restores over a database that is there",
			Rules: []string{"G6", "L7"}, Step: 4, Run: onSQLiteProject(neverRestoresOverADatabase)},
		{Says: "refuses to restore a backup that is damaged",
			Rules: []string{"G6", "L7"}, Step: 4, Run: onSQLiteProject(refusesADamagedCopy)},
	}
}

// projectWithBackup is a project with one parcel, and the backup that was made while its server worked.
type projectWithBackup struct {
	project

	files  *os.Root
	parcel string
}

func (p project) createBackup(ctx context.Context) (projectWithBackup, error) {
	files, err := os.OpenRoot(p.program.Directory)
	if err != nil {
		return projectWithBackup{}, err
	}

	one := projectWithBackup{project: p, files: files}

	return one, onServer(p.settings, one.backUp)(ctx, Witness{Program: p.program})
}

func (p *projectWithBackup) backUp(ctx context.Context, server *program.Server) error {
	address, _, err := register(ctx, api.Client{Address: server.Address})
	p.parcel = address

	if err == nil {
		err = p.succeeds(ctx, program.Backup)
	}

	if err != nil {
		return err
	}

	copies, err := fs.ReadDir(p.files.FS(), backupFolder)
	if err != nil || len(copies) != 1 {
		return errors.Join(err, fmt.Errorf("the folder of the backups holds %v, expected one file", copies))
	}

	return p.files.Rename(backupFolder+"/"+copies[0].Name(), backupCopy)
}

// destroyDatabase deletes the database, and the files that SQLite keeps beside it.
func (p *projectWithBackup) destroyDatabase() error {
	files, err := fs.Glob(p.files.FS(), databaseFile+"*")
	for _, file := range files {
		err = errors.Join(err, p.files.Remove(file))
	}

	return err
}

func (p *projectWithBackup) hasTheParcel(ctx context.Context) error {
	return onServer(p.settings, func(ctx context.Context, server *program.Server) error {
		return api.Client{Address: server.Address}.Get(ctx, p.parcel).Is(http.StatusOK)
	})(ctx, Witness{Program: p.program})
}

func restoresADestroyedDatabase(ctx context.Context, own project) error {
	one, err := own.createBackup(ctx)
	if err != nil {
		return err
	}

	if err := one.destroyDatabase(); err != nil {
		return err
	}

	if err := one.succeeds(ctx, program.Restore); err != nil {
		return err
	}

	return one.hasTheParcel(ctx)
}

func neverRestoresOverADatabase(ctx context.Context, own project) error {
	one, err := own.createBackup(ctx)
	if err != nil {
		return err
	}

	if err := one.refuses(ctx, databaseFile, program.Restore); err != nil {
		return err
	}

	return one.hasTheParcel(ctx)
}

func refusesADamagedCopy(ctx context.Context, own project) error {
	one, err := own.createBackup(ctx)
	if err != nil {
		return err
	}

	content, err := one.files.ReadFile(backupCopy)
	if err != nil || len(content) <= pageSize {
		return errors.Join(err, fmt.Errorf("the backup has %d bytes", len(content)))
	}

	damaged := string(content[:pageSize]) + strings.Repeat("x", len(content)-pageSize)
	if err := errors.Join(one.files.WriteFile(backupCopy, []byte(damaged), 0o600), one.destroyDatabase()); err != nil {
		return err
	}

	if err := one.refuses(ctx, backupCopy, program.Restore); err != nil {
		return err
	}

	if _, err := one.files.Stat(databaseFile); err == nil {
		return errors.New("the damaged backup took the place of the database")
	}

	return nil
}
