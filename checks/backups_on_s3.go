package checks

import (
	"context"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/orbelhq/conformance/program"
)

func backupsOnS3() []Check {
	return []Check{
		{Says: "sends a backup to S3, keeps it in its folder, and brings it back from S3 once the folder is lost",
			Rules: []string{"G5", "G6"}, Step: 10, Run: onBackupBucket(restoresFromS3)},
		{Says: "shows the backups of its folder and those of S3",
			Rules: []string{"G6"}, Step: 10, Run: onBackupBucket(showsBothPlaces)},
		{Says: "refuses to restore a backup that is damaged on S3",
			Rules: []string{"G6"}, Step: 10, Run: onBackupBucket(refusesADamagedCopyOfS3)},
		{Says: "keeps the backup in its folder when S3 is cut, says that it failed, and restores it without S3",
			Rules: []string{"G5", "G6"}, Step: 10, Run: onBackupBucket(keepsABackupThatIsNotSent)},
		{Says: "erases no old backup from S3",
			Rules: []string{"G11"}, Step: 13, Run: onBackupBucket(erasesNothingFromS3)},
		{Says: "refuses to start with a wrong store of backups, or with S3 and one of its settings missing",
			Rules: []string{"G5", "K19", "L9"}, Step: 10, Run: refusesWrongStoresIn("BACKUP_STORE")},
	}
}

// onBackupBucket gives a check a project that sent its backup to the bucket.
func onBackupBucket(
	run func(context.Context, backedUpProject, s3Bucket) error,
) func(context.Context, Witness) error {
	return onBucket("BACKUP_STORE", func(ctx context.Context, own project, bucket s3Bucket) error {
		return own.toBackUpOnSQLite().withBackup(ctx, func(ctx context.Context, own backedUpProject) error {
			return run(ctx, own, bucket)
		})
	})
}

// renameBackup gives the copy of the bucket another name, in the same place, and answers its new path.
func (b s3Bucket) renameBackup(ctx context.Context, name string) (string, error) {
	sent, err := b.pathOfTheBackup(ctx)
	if err != nil {
		return "", err
	}

	renamed := path.Join(path.Dir(sent), name)
	_, err = b.service.Run(ctx, fmt.Sprintf("mv '%s' '%s'", sent, renamed))

	return renamed, err
}

// deleteDatabaseAndBackups deletes the database and the folder of the backups.
func (p *backedUpProject) deleteDatabaseAndBackups() error {
	return errors.Join(p.deleteSQLite(), p.files.RemoveAll(backupFolder))
}

// pathOfTheBackup finds the only object of the bucket that is a SQLite database.
func (b s3Bucket) pathOfTheBackup(ctx context.Context) (string, error) {
	paths, err := b.storage().pathsWith(ctx, "SQLite format 3")
	if err != nil || len(paths) != 1 {
		return "", errors.Join(err, fmt.Errorf("the backups of the bucket are %q, expected one", paths))
	}

	return "/srv/" + bucketName + "/" + filepath.ToSlash(paths[0]), nil
}

func restoresFromS3(ctx context.Context, own backedUpProject, bucket s3Bucket) error {
	_, err := bucket.renameBackup(ctx, program.SQLiteBackup)

	return errors.Join(
		err, own.deleteDatabaseAndBackups(), own.succeeds(ctx, program.RestoreSQLite), own.isBack(ctx),
	)
}

func showsBothPlaces(ctx context.Context, own backedUpProject, bucket s3Bucket) error {
	_, err := bucket.renameBackup(ctx, program.OtherBackup)

	return errors.Join(err, own.showsBackups(ctx, program.SQLiteBackup, program.OtherBackup))
}

func refusesADamagedCopyOfS3(ctx context.Context, own backedUpProject, bucket s3Bucket) error {
	sent, err := bucket.renameBackup(ctx, program.SQLiteBackup)
	if err != nil {
		return err
	}

	_, err = bucket.service.Run(ctx, fmt.Sprintf("truncate -s %d '%s'", pageSize, sent))

	return errors.Join(
		err,
		own.deleteDatabaseAndBackups(),
		own.refuses(ctx, program.SQLiteBackup, program.RestoreSQLite),
		own.hasNoDatabase(),
	)
}

// keepsABackupThatIsNotSent restores the kept copy while S3 is still cut: the folder comes first.
func keepsABackupThatIsNotSent(ctx context.Context, own backedUpProject, bucket s3Bucket) error {
	if err := own.files.RemoveAll(backupFolder); err != nil {
		return err
	}

	bucket.proxy.Cut()

	result, err := own.program.Run(ctx, own.settings, program.Backup)
	if err != nil {
		return err
	}

	if result.Code == 0 || strings.Contains(result.Text, bucket.service.Password()) {
		return fmt.Errorf("the backup ends well, or shows the secret, code %d: %.800s", result.Code, result.Text)
	}

	err = errors.Join(
		holdsEvent(result, "backup.failed", "error"),
		own.renameOnlyCopy(),
		own.deleteSQLite(),
		own.succeeds(ctx, program.RestoreSQLite),
	)

	bucket.proxy.Restore()

	return errors.Join(err, own.isBack(ctx))
}

// erasesNothingFromS3 has the same old copy in both places.
func erasesNothingFromS3(ctx context.Context, own backedUpProject, bucket s3Bucket) error {
	old, err := own.addOldCopy(31 * day)
	if err != nil {
		return err
	}

	sent, err := bucket.renameBackup(ctx, old)
	if err != nil {
		return err
	}

	_, err = bucket.service.Run(ctx, fmt.Sprintf("touch -d '2020-01-01 00:00:00' '%s'", sent))
	if err = errors.Join(err, own.succeeds(ctx, program.Backup)); err != nil {
		return err
	}

	copies, err := own.copies()
	if err != nil || slices.Contains(copies, old) {
		return errors.Join(err, fmt.Errorf("the folder still holds %s", old))
	}

	_, err = bucket.service.Run(ctx, "ls '"+sent+"'")

	return err
}
