package program

import (
	"context"
	"os/exec"
)

// UserPassword is the first password of every user that these commands create.
const UserPassword = "seven green lamps of the user"

// CreateMember creates member@example.com, whose role opens no guard.
func CreateMember(ctx context.Context) *exec.Cmd {
	return exec.CommandContext(
		ctx, "./program", "run", "CreateUser", "email=member@example.com", "password="+UserPassword, "role=member",
	)
}

// CreateTeammate creates teammate@example.com, whose role opens the guard `TeamOnly`.
func CreateTeammate(ctx context.Context) *exec.Cmd {
	return exec.CommandContext(
		ctx, "./program", "run", "CreateUser", "email=teammate@example.com", "password="+UserPassword, "role=team",
	)
}

// CreateManager creates manager@example.com, whose role opens every guard.
func CreateManager(ctx context.Context) *exec.Cmd {
	return exec.CommandContext(
		ctx, "./program", "run", "CreateUser", "email=manager@example.com", "password="+UserPassword, "role=manager",
	)
}

// CreateUserWithInvalidEmail sends an email that is not one.
func CreateUserWithInvalidEmail(ctx context.Context) *exec.Cmd {
	return exec.CommandContext(
		ctx, "./program", "run", "CreateUser", "email=nobody", "password="+UserPassword, "role=member",
	)
}

// CreateUserWithoutRole forgets a required field.
func CreateUserWithoutRole(ctx context.Context) *exec.Cmd {
	return exec.CommandContext(
		ctx, "./program", "run", "CreateUser", "email=member@example.com", "password="+UserPassword,
	)
}

// CreateUserWithUnknownField sends a field that the action does not have.
func CreateUserWithUnknownField(ctx context.Context) *exec.Cmd {
	return exec.CommandContext(
		ctx, "./program", "run", "CreateUser", "email=member@example.com", "password="+UserPassword, "role=member",
		"colour=blue",
	)
}

// WriteNote stores a note.
func WriteNote(ctx context.Context) *exec.Cmd {
	return exec.CommandContext(ctx, "./program", "run", "WriteNote", "text=hello")
}

// WriteRefusedNote runs an action that stores a note, then refuses it.
func WriteRefusedNote(ctx context.Context) *exec.Cmd {
	return exec.CommandContext(ctx, "./program", "run", "WriteRefusedNote", "text=hello")
}

// Greet runs an action whose name is in two domains.
func Greet(ctx context.Context) *exec.Cmd {
	return exec.CommandContext(ctx, "./program", "run", "Greet")
}

// RunUnknownAction runs an action that no domain has.
func RunUnknownAction(ctx context.Context) *exec.Cmd {
	return exec.CommandContext(ctx, "./program", "run", "PaintNote", "text=hello")
}

// PassCheckpoint runs the action of the witness `request-order`.
func PassCheckpoint(ctx context.Context) *exec.Cmd {
	return exec.CommandContext(ctx, "./program", "run", "PassCheckpoint", "outcome=done")
}
