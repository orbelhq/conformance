package checks

import (
	"context"
	"fmt"
	"net/http"
	"slices"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

const hidden = "[redacted]"

func hiddenFields() []Check {
	return []Check{
		{Says: "hides the log fields whose name announces a secret or a person",
			Rules: []string{"O29"}, Step: 2, Run: hidesPrivateFields},
		{Says: "hides the log fields that the project names, and never those of the core",
			Rules: []string{"O29"}, Step: 2,
			Run: onServer(program.Settings{"LOG_HIDDEN_FIELDS": "diagnosis,request_id"}, hidesTheFieldsOfTheProject)},
	}
}

// privateFields have one word of the rule each, in the different ways to write a name.
func privateFields() []string {
	return []string{
		"user.password", "client_secret", "resetToken", "Authorization", "session.cookie", "credential",
		"api_key", "private_key",
		"EMAIL", "customer.phone", "customerPhone", "iban", "card_number", "pin", "otp",
	}
}

func hidesPrivateFields(ctx context.Context, witness Witness) error {
	return redactsFields(ctx, witness.Server, privateFields(), []string{"shipping.id", "diagnosis"})
}

func hidesTheFieldsOfTheProject(ctx context.Context, server *program.Server) error {
	return redactsFields(ctx, server, append(privateFields(), "diagnosis"), []string{"shipping.id"})
}

func redactsFields(ctx context.Context, server *program.Server, private, readable []string) error {
	const text = "seven green lamps"

	answer := api.Client{Address: server.Address}.Post(ctx, privateRemarks, "{"+field("text", text)+"}")
	if err := answer.Is(http.StatusNoContent); err != nil {
		return err
	}

	// The lines are found by their request_id: a core that hides it fails here.
	lines, err := server.Output.WaitForRequestLines(ctx, answer.RequestID)
	if err != nil {
		return err
	}

	number := slices.IndexFunc(lines, func(line program.Line) bool { return line["event.name"] == "remark.private" })
	if number < 0 {
		return fmt.Errorf("no remark.private line for the request %s", answer.RequestID)
	}

	for _, name := range private {
		if lines[number][name] != hidden {
			return fmt.Errorf("the field %s is %v, expected %s", name, lines[number][name], hidden)
		}
	}

	for _, name := range readable {
		if lines[number][name] != text {
			return fmt.Errorf("the field %s is %v, expected %q", name, lines[number][name], text)
		}
	}

	return nil
}
