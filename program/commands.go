package program

import (
	"context"
	"os/exec"
)

// Command prepares the program for one of the things that it can be asked to do.
type Command func(context.Context) *exec.Cmd

// Serve answers the requests, until the program is stopped.
func Serve(ctx context.Context) *exec.Cmd {
	return exec.CommandContext(ctx, "./program", "serve")
}

// Migrate brings the database up to date.
func Migrate(ctx context.Context) *exec.Cmd {
	return exec.CommandContext(ctx, "./program", "migrate")
}

// Backup copies the database into the folder `backups` of the project.
func Backup(ctx context.Context) *exec.Cmd {
	return exec.CommandContext(ctx, "./program", "backup", "backups")
}

// Restore brings the database back from the file `backups/copy`.
func Restore(ctx context.Context) *exec.Cmd {
	return exec.CommandContext(ctx, "./program", "restore", "backups/copy")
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

// MisspellPreview gives the feature `preview` a state that does not exist.
func MisspellPreview(ctx context.Context) *exec.Cmd {
	return exec.CommandContext(ctx, "./program", "feature", "preview", "maybe")
}

// OpenUnknown opens a feature that no route names.
func OpenUnknown(ctx context.Context) *exec.Cmd {
	return exec.CommandContext(ctx, "./program", "feature", "nothing", "on")
}

// CreateAdministrator creates the account of administrator@example.com, with the role `team`.
func CreateAdministrator(ctx context.Context) *exec.Cmd {
	return exec.CommandContext(ctx, "./program", "user", "create", "administrator@example.com", "--role", "team")
}

// CreateMember creates the account of member@example.com, without a role.
func CreateMember(ctx context.Context) *exec.Cmd {
	return exec.CommandContext(ctx, "./program", "user", "create", "member@example.com")
}

// AddTeamRoleToMember gives the role `team` to member@example.com.
func AddTeamRoleToMember(ctx context.Context) *exec.Cmd {
	return exec.CommandContext(ctx, "./program", "user", "add-role", "member@example.com", "team")
}

// ResetMemberPassword gives a new temporary password to member@example.com.
func ResetMemberPassword(ctx context.Context) *exec.Cmd {
	return exec.CommandContext(ctx, "./program", "user", "reset-password", "member@example.com")
}
