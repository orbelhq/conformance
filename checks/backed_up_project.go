package checks

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"

	"github.com/orbelhq/conformance/program"
)

const (
	// backupFolder is where `backup` puts its copies, in the folder of a project.
	backupFolder     = "backups"
	sqliteBackupPath = backupFolder + "/" + program.SQLiteBackup
)

// backedUpProject is a project with one parcel, and the backup that was made while its server worked.
type backedUpProject struct {
	project

	files   *os.Root
	address string
	// parcel is what the API answered for the parcel before the backup.
	parcel string
}

func onBackedUpSQLite(run func(context.Context, backedUpProject) error) func(context.Context, Witness) error {
	return onSQLiteProject(func(ctx context.Context, own project) error { return own.withBackup(ctx, run) })
}

func (p project) withBackup(ctx context.Context, run func(context.Context, backedUpProject) error) error {
	files, err := os.OpenRoot(p.program.Directory)
	if err != nil {
		return err
	}

	own := backedUpProject{project: p, files: files}

	err = p.withServer(ctx, nil, own.backUp)
	if err == nil {
		err = run(ctx, own)
	}

	return errors.Join(err, files.Close())
}

// hasNoDatabase accepts a file without any byte.
func (p *backedUpProject) hasNoDatabase() error {
	file, err := p.files.Stat(databaseFile)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}

	if err == nil && file.Size() > 0 {
		err = errors.New("something took the place of the database")
	}

	return err
}

// backUp creates the parcel and makes the backup while the server runs. The label has what a copy of the text must not
// change.
func (p *backedUpProject) backUp(ctx context.Context, server projectServer) error {
	created := server.client.Post(ctx, parcels, parcelBody(field("label", "L'été: \"50 %\" \\ -- ; \n 🚲")))

	var parcel parcelView
	if err := created.Read(http.StatusCreated, &parcel); err != nil {
		return err
	}

	p.address = parcels + "/" + parcel.ID

	before := server.client.Get(ctx, p.address)
	p.parcel = before.Body

	if err := errors.Join(before.Is(http.StatusOK), p.succeeds(ctx, program.Backup)); err != nil {
		return err
	}

	return p.renameOnlyCopy()
}

// renameOnlyCopy gives the only copy of the folder the name that the command to restore knows.
func (p *backedUpProject) renameOnlyCopy() error {
	copies, err := fs.ReadDir(p.files.FS(), backupFolder)
	if err != nil || len(copies) != 1 {
		return errors.Join(err, fmt.Errorf("the folder of the backups holds %v, expected one file", copies))
	}

	return p.files.Rename(backupFolder+"/"+copies[0].Name(), sqliteBackupPath)
}

// isBack checks that the API answers for the parcel as it did before the backup.
func (p *backedUpProject) isBack(ctx context.Context) error {
	return p.withServer(ctx, nil, func(ctx context.Context, server projectServer) error {
		answer := server.client.Get(ctx, p.address)

		err := answer.Is(http.StatusOK)
		if err == nil && answer.Body != p.parcel {
			err = answer.Wrong("the parcel changed: it was %s", p.parcel)
		}

		return err
	})
}
