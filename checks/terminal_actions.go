package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/orbelhq/conformance/program"
)

func terminalActions() []Check {
	return []Check{
		{Says: "runs no action that has an optional list or an optional group of fields, and says it",
			Rules: []string{"L26"}, Step: 6, Run: onAccountServer(nil, refusesListsAndGroups)},
		{Says: "runs an action from the terminal, for the caller `system`",
			Rules: []string{"L26", "F34"}, Step: 6, Run: onAccountServer(nil, runsAsSystem)},
		{Says: "checks the fields of an action that runs from the terminal",
			Rules: []string{"L26"}, Step: 6, Run: onAccountServer(nil, checksFieldsFromTheTerminal)},
		{Says: "stores nothing when an action that runs from the terminal refuses",
			Rules: []string{"L26"}, Step: 6, Run: onAccountServer(nil, storesNothingOfARefusedAction)},
		{Says: "refuses to run an action that nobody has, or that two domains have",
			Rules: []string{"L26"}, Step: 6, Run: onAccountServer(nil, refusesUnknownAndAmbiguousActions)},
		{Says: "asks no guard and counts no limit for an action that runs from the terminal",
			Rules: []string{"L26", "Y7"}, Step: 6, Run: onAccountServer(nil, withMember(skipsGuardsAndLimits))},
	}
}

// checkSystemNoteCount checks how many notes the caller `system` wrote.
func (s accountServer) checkSystemNoteCount(ctx context.Context, expected int) error {
	var view struct {
		Count int `json:"count"`
	}

	err := s.client.Get(ctx, "/v1/note-counts?ownerId=system").Read(http.StatusOK, &view)
	if err == nil && view.Count != expected {
		err = fmt.Errorf("the caller system has %d notes, expected %d", view.Count, expected)
	}

	return err
}

// refusesListsAndGroups gives every required field: only the optional list, or the optional group, is in the way.
func refusesListsAndGroups(ctx context.Context, server accountServer) error {
	return errors.Join(
		server.refuses(ctx, "WriteTaggedNote", program.WriteTaggedNote),
		server.refuses(ctx, "WriteAuthoredNote", program.WriteAuthoredNote),
		server.checkSystemNoteCount(ctx, 0),
	)
}

func runsAsSystem(ctx context.Context, server accountServer) error {
	return errors.Join(
		server.checkSystemNoteCount(ctx, 0),
		server.succeeds(ctx, program.WriteNote),
		server.checkSystemNoteCount(ctx, 1),
	)
}

func checksFieldsFromTheTerminal(ctx context.Context, server accountServer) error {
	return errors.Join(
		server.refuses(ctx, "email", program.CreateUserWithInvalidEmail),
		server.refuses(ctx, "role", program.CreateUserWithoutRole),
		server.refuses(ctx, "colour", program.CreateUserWithUnknownField),
		// None of them created this user.
		server.succeeds(ctx, program.CreateMember),
	)
}

func storesNothingOfARefusedAction(ctx context.Context, server accountServer) error {
	return errors.Join(
		server.refuses(ctx, "This note is refused.", program.WriteRefusedNote),
		server.checkSystemNoteCount(ctx, 0),
		server.succeeds(ctx, program.CreateMember),
		server.refuses(ctx, "already used", program.CreateMember),
	)
}

func refusesUnknownAndAmbiguousActions(ctx context.Context, server accountServer) error {
	return errors.Join(
		server.refuses(ctx, "PaintNote", program.RunUnknownAction),
		server.refuses(ctx, "Greet", program.Greet),
	)
}

func skipsGuardsAndLimits(ctx context.Context, server accountServer, member user) error {
	admin, err := server.createSignedInUser(ctx, adminEmail, program.CreateAdmin)
	if err != nil {
		return err
	}

	newUser := func(email string) string {
		return "{" + field("email", email) + "," + field("password", program.UserPassword) + `,"role":"member"}`
	}

	return errors.Join(
		isForbidden(member.send(ctx, http.MethodPost, users, newUser("first@example.com"))),
		admin.send(ctx, http.MethodPost, users, newUser("first@example.com")).Is(http.StatusCreated),
		isRateLimited(admin.send(ctx, http.MethodPost, users, newUser("second@example.com"))),
		server.succeeds(ctx, program.CreateTeammate),
	)
}
