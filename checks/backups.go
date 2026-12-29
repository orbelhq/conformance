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
		{Says: "brings back a SQLite database from its backup, once it is destroyed", Rules: []string{"G5", "L3"}, Step: 4, Run: onFile(bringsBack)},
		{Says: "never restores over a database that is there", Rules: []string{"G6", "L7"}, Step: 4, Run: onFile(keepsWhatIsThere)},
		{Says: "refuses to restore a backup that is damaged", Rules: []string{"G6", "L7"}, Step: 4, Run: onFile(refusesADamagedCopy)},
	}
}

// saved is a project with one parcel, and the backup that was made while its server worked.
type saved struct {
	project

	files  *os.Root
	parcel string
}

func (p project) saved(ctx context.Context) (saved, error) {
	files, err := os.OpenRoot(p.program.Directory)
	if err != nil {
		return saved{}, err
	}

	one := saved{project: p, files: files}

	return one, onServer(p.settings, one.save)(ctx, Bench{Program: p.program})
}

func (s *saved) save(ctx context.Context, server *program.Server) error {
	address, _, err := register(ctx, api.Client{Address: server.Address})
	s.parcel = address

	if err == nil {
		err = s.does(ctx, program.Backup)
	}

	if err != nil {
		return err
	}

	copies, err := fs.ReadDir(s.files.FS(), backupFolder)
	if err != nil || len(copies) != 1 {
		return errors.Join(err, fmt.Errorf("the folder of the backups holds %v, expected one file", copies))
	}

	return s.files.Rename(backupFolder+"/"+copies[0].Name(), backupCopy)
}

// destroy deletes the database, and the files that SQLite keeps beside it.
func (s *saved) destroy() error {
	files, err := fs.Glob(s.files.FS(), databaseFile+"*")
	for _, file := range files {
		err = errors.Join(err, s.files.Remove(file))
	}

	return err
}

func (s *saved) hasTheParcel(ctx context.Context) error {
	return onServer(s.settings, func(ctx context.Context, server *program.Server) error {
		return api.Client{Address: server.Address}.Get(ctx, s.parcel).Is(http.StatusOK)
	})(ctx, Bench{Program: s.program})
}

func bringsBack(ctx context.Context, own project) error {
	one, err := own.saved(ctx)
	if err != nil {
		return err
	}

	if err := one.destroy(); err != nil {
		return err
	}

	if err := one.does(ctx, program.Restore); err != nil {
		return err
	}

	return one.hasTheParcel(ctx)
}

func keepsWhatIsThere(ctx context.Context, own project) error {
	one, err := own.saved(ctx)
	if err != nil {
		return err
	}

	if err := one.refuses(ctx, databaseFile, program.Restore); err != nil {
		return err
	}

	return one.hasTheParcel(ctx)
}

func refusesADamagedCopy(ctx context.Context, own project) error {
	one, err := own.saved(ctx)
	if err != nil {
		return err
	}

	content, err := one.files.ReadFile(backupCopy)
	if err != nil || len(content) <= pageSize {
		return errors.Join(err, fmt.Errorf("the backup has %d bytes", len(content)))
	}

	damaged := string(content[:pageSize]) + strings.Repeat("x", len(content)-pageSize)
	if err := errors.Join(one.files.WriteFile(backupCopy, []byte(damaged), 0o600), one.destroy()); err != nil {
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
