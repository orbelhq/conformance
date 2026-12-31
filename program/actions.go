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

// CreateAdmin creates admin@example.com, whose role opens every guard.
func CreateAdmin(ctx context.Context) *exec.Cmd {
	return exec.CommandContext(
		ctx, "./program", "run", "CreateUser", "email=admin@example.com", "password="+UserPassword, "role=admin",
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

// WriteTaggedNote asks for an action that has an optional list, `tags`.
func WriteTaggedNote(ctx context.Context) *exec.Cmd {
	return exec.CommandContext(ctx, "./program", "run", "WriteTaggedNote", "text=hello")
}

// WriteAuthoredNote asks for an action that has an optional group of fields, `author`.
func WriteAuthoredNote(ctx context.Context) *exec.Cmd {
	return exec.CommandContext(ctx, "./program", "run", "WriteAuthoredNote", "text=hello")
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

// UnknownUser is an identifier that no user of a witness has.
const UnknownUser = "01a2bebf-bad9-7eff-9eb7-f547342e8c61"

// ResetMFAOfUnknownUser asks for the code of a user who does not exist.
func ResetMFAOfUnknownUser(ctx context.Context) *exec.Cmd {
	return exec.CommandContext(ctx, "./program", "run", "ResetMfa", "userId="+UnknownUser)
}
