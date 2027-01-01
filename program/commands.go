package program

import (
	"context"
	"os/exec"
)

// These are names of copies, as the core writes them: the date and the time of the copy, then its kind.
const (
	SQLiteBackup     = "app-20270105-090000.db"
	PostgreSQLBackup = "app-20270105-090000.dump"
	MySQLBackup      = "app-20270105-090000.sql"
	OtherBackup      = "app-20200101-000000.db"
)

// Command prepares the program for one of the things that it can be asked to do.
type Command func(context.Context) *exec.Cmd

// Serve answers the requests, until the program is stopped.
func Serve(ctx context.Context) *exec.Cmd {
	return exec.CommandContext(ctx, "./program", "serve")
}

// ServeWithWorker answers the requests and does the background work, until the program is stopped.
func ServeWithWorker(ctx context.Context) *exec.Cmd {
	return exec.CommandContext(ctx, "./program", "serve", "--with-worker")
}

// Work does the background work, until the program is stopped.
func Work(ctx context.Context) *exec.Cmd {
	return exec.CommandContext(ctx, "./program", "worker")
}

// ShowJobs lists what waits, what is planned and what is set aside.
func ShowJobs(ctx context.Context) *exec.Cmd {
	return exec.CommandContext(ctx, "./program", "jobs")
}

// RetryJobs tries again everything that is set aside.
func RetryJobs(ctx context.Context) *exec.Cmd {
	return exec.CommandContext(ctx, "./program", "jobs", "retry", "--all")
}

// Migrate brings the database up to date.
func Migrate(ctx context.Context) *exec.Cmd {
	return exec.CommandContext(ctx, "./program", "migrate")
}

// Backup copies the database into the folder `backups` of the project.
func Backup(ctx context.Context) *exec.Cmd {
	return exec.CommandContext(ctx, "./program", "backup")
}

// BackupDaily makes a backup each day, until the program is stopped.
func BackupDaily(ctx context.Context) *exec.Cmd {
	return exec.CommandContext(ctx, "./program", "backup", "--daily")
}

// ShowBackups lists the copies that can be restored.
func ShowBackups(ctx context.Context) *exec.Cmd {
	return exec.CommandContext(ctx, "./program", "restore")
}

// RestoreSQLite brings a SQLite database back from its copy SQLiteBackup.
func RestoreSQLite(ctx context.Context) *exec.Cmd {
	return exec.CommandContext(ctx, "./program", "restore", SQLiteBackup)
}

// RestorePostgreSQL brings a PostgreSQL database back from its copy PostgreSQLBackup.
func RestorePostgreSQL(ctx context.Context) *exec.Cmd {
	return exec.CommandContext(ctx, "./program", "restore", PostgreSQLBackup)
}

// RestoreMySQL brings a MySQL database back from its copy MySQLBackup.
func RestoreMySQL(ctx context.Context) *exec.Cmd {
	return exec.CommandContext(ctx, "./program", "restore", MySQLBackup)
}

// RestoreOther asks for a copy that does not exist.
func RestoreOther(ctx context.Context) *exec.Cmd {
	return exec.CommandContext(ctx, "./program", "restore", OtherBackup)
}

// ShowFeatures lists the addresses that a feature opens.
func ShowFeatures(ctx context.Context) *exec.Cmd {
	return exec.CommandContext(ctx, "./program", "feature")
}

// OpenPreview opens the feature `preview` to everybody.
func OpenPreview(ctx context.Context) *exec.Cmd {
	return exec.CommandContext(ctx, "./program", "feature", "preview", "on")
}

// ClosePreview closes the feature `preview`.
func ClosePreview(ctx context.Context) *exec.Cmd {
	return exec.CommandContext(ctx, "./program", "feature", "preview", "off")
}

// OpenPreviewToTen opens the feature `preview` to ten callers out of a hundred.
func OpenPreviewToTen(ctx context.Context) *exec.Cmd {
	return exec.CommandContext(ctx, "./program", "feature", "preview", "10%")
}

// OpenPreviewToTwenty opens the feature `preview` to twenty callers out of a hundred.
func OpenPreviewToTwenty(ctx context.Context) *exec.Cmd {
	return exec.CommandContext(ctx, "./program", "feature", "preview", "20%")
}

// OpenPreviewToHalf opens the feature `preview` to fifty callers out of a hundred.
func OpenPreviewToHalf(ctx context.Context) *exec.Cmd {
	return exec.CommandContext(ctx, "./program", "feature", "preview", "50%")
}

// OpenPreviewToTeam opens the feature `preview` to the callers whom the guard `TeamOnly` lets in.
func OpenPreviewToTeam(ctx context.Context) *exec.Cmd {
	return exec.CommandContext(ctx, "./program", "feature", "preview", "TeamOnly")
}

// MisspellPreview gives the feature `preview` a state that does not exist.
func MisspellPreview(ctx context.Context) *exec.Cmd {
	return exec.CommandContext(ctx, "./program", "feature", "preview", "maybe")
}

// OpenUnknown opens a feature that no route names.
func OpenUnknown(ctx context.Context) *exec.Cmd {
	return exec.CommandContext(ctx, "./program", "feature", "nothing", "on")
}
