package program

import (
	"context"
	"os/exec"
)

// Word is what a program is asked to do.
type Word int

const (
	// Serve answers the requests, until the program is stopped.
	Serve Word = iota
	// Migrate brings the database up to date.
	Migrate
	// Backup copies the database into the folder `backups` of the project.
	Backup
	// Restore brings the database back from the file `backups/copy`.
	Restore
)

func (w Word) command(ctx context.Context) *exec.Cmd {
	switch w {
	case Migrate:
		return exec.CommandContext(ctx, "./program", "migrate")
	case Backup:
		return exec.CommandContext(ctx, "./program", "backup", "backups")
	case Restore:
		return exec.CommandContext(ctx, "./program", "restore", "backups/copy")
	case Serve:
	}

	return exec.CommandContext(ctx, "./program", "serve")
}
