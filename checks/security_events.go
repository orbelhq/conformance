package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

func securityEvents() []Check {
	return []Check{
		{Says: "logs who signs in, who fails and who signs out", Rules: []string{"O12", "P9"}, Step: 6, Run: onAccountServer(nil, withMember(logsSignIns))},
		{Says: "logs who changed an account, and which one", Rules: []string{"O12", "P9"}, Step: 6, Run: onAccountServer(nil, withManagedAccount(logsAccountChanges))},
		{Says: "logs the requests that it refuses", Rules: []string{"O12", "P9"}, Step: 6, Run: onAccountServer(nil, withManagedAccount(logsRefusals))},
	}
}

// securityEvent is a line that the request of this answer must leave in the logs.
type securityEvent struct {
	answer api.Answer
	name   string
	level  string
}

// securityEventNames are the only lines that can hold the address of the caller.
func securityEventNames() []string {
	return []string{
		"authn_login_success", "authn_login_fail", "authn_token_created", "authn_token_revoked", "authn_password_change",
		"user_created", "user_suspended", "user_resumed", "user_erased", "user_role_given", "user_role_removed",
		"authz_fail", "excess_rate_limit_exceeded", "input_validation_fail",
	}
}

func logsSignIns(ctx context.Context, server accountServer, member user) error {
	phone, err := member.signInAgain(ctx, field("deviceName", "phone"))
	if err != nil {
		return err
	}

	shown, err := member.sessionsByDevice(ctx)
	if err != nil {
		return err
	}

	other, err := member.signInAgain(ctx)
	if err != nil {
		return err
	}

	signedIn := member.signIn(ctx)
	failures := []error{server.logsEvents(
		ctx,
		securityEvent{signedIn, "authn_login_success", "info"},
		securityEvent{signedIn, "authn_token_created", "info"},
		securityEvent{server.userWithWrongPassword(memberEmail).signIn(ctx), "authn_login_fail", "warn"},
		securityEvent{server.userWithWrongPassword("unknown@example.com").signIn(ctx), "authn_login_fail", "warn"},
		securityEvent{other.send(ctx, http.MethodDelete, currentSession, ""), "authn_token_revoked", "info"},
		securityEvent{member.send(ctx, http.MethodDelete, sessions+"/"+shown["phone"].ID, ""), "authn_token_revoked", "info"},
		securityEvent{member.changePassword(ctx, replacementPassword), "authn_password_change", "info"},
	)}

	return errors.Join(append(failures, server.logsNothingPrivate(member.token, phone.token, other.token))...)
}

func logsAccountChanges(ctx context.Context, server managedAccount) error {
	address := members + "/" + server.memberID
	manage := func(action, body string) api.Answer {
		return server.administrator.send(ctx, http.MethodPost, address+action, body)
	}

	created := server.administrator.send(ctx, http.MethodPost, members, withEmail("new@example.com"))
	newID := strings.TrimPrefix(created.Headers.Get("Location"), members+"/")

	return errors.Join(
		server.logsChange(ctx, newID, securityEvent{created, "user_created", "info"}),
		server.logsChange(ctx, server.memberID, securityEvent{manage("/roles", teamRole), "user_role_given", "info"}),
		server.logsChange(ctx, server.memberID, securityEvent{manage("/role-removals", teamRole), "user_role_removed", "info"}),
		server.logsChange(ctx, server.memberID, securityEvent{manage("/suspensions", ""), "user_suspended", "info"}),
		server.logsChange(ctx, server.memberID, securityEvent{manage("/resumptions", ""), "user_resumed", "info"}),
		server.logsChange(ctx, server.memberID, securityEvent{manage("/erasures", ""), "user_erased", "info"}),
		server.logsNothingPrivate(server.administrator.token, server.member.token),
	)
}

// logsChange checks that the line names the administrator in `user.id`, and the changed account in another field.
func (m managedAccount) logsChange(ctx context.Context, accountID string, event securityEvent) error {
	line, err := m.eventLine(ctx, event)
	if err != nil {
		return err
	}

	hasAccount := false
	for name, value := range line {
		hasAccount = hasAccount || (name != "user.id" && value == accountID)
	}

	if line["user.id"] != m.administratorID || !hasAccount {
		return fmt.Errorf("the line does not say that %s changed the account %q: %v", m.administratorID, accountID, line)
	}

	return m.logsEvents(ctx, event)
}

func logsRefusals(ctx context.Context, server managedAccount) error {
	const wrongValue = "777777777777"

	invalid := server.member.send(ctx, http.MethodPost, notes, `{"text":`+wrongValue+`}`)
	forbidden := server.member.send(ctx, http.MethodPost, members, withEmail("new@example.com"))
	limited := api.Answer{}

	for range signInsPerEmail + 1 {
		limited = server.userWithWrongPassword("unknown@example.com").signIn(ctx)
	}

	line, err := server.eventLine(ctx, securityEvent{invalid, "input_validation_fail", "info"})
	if err == nil && (!strings.Contains(fmt.Sprint(line), "text") || strings.Contains(fmt.Sprint(line), wrongValue)) {
		err = fmt.Errorf("the line must name the wrong field, without its value: %v", line)
	}

	return errors.Join(
		err,
		server.logsEvents(
			ctx,
			securityEvent{invalid, "input_validation_fail", "info"},
			securityEvent{forbidden, "authz_fail", "warn"},
			securityEvent{limited, "excess_rate_limit_exceeded", "warn"},
		),
		server.logsNothingPrivate(server.administrator.token, server.member.token),
	)
}

func (s accountServer) logsEvents(ctx context.Context, events ...securityEvent) error {
	failures := make([]error, 0, len(events))

	for _, event := range events {
		line, err := s.eventLine(ctx, event)
		if err == nil && (line["level"] != event.level || line["client.address"] != "127.0.0.1") {
			err = fmt.Errorf("expected the level %s and the client.address 127.0.0.1: %v", event.level, line)
		}

		failures = append(failures, err)
	}

	return errors.Join(failures...)
}

func (s accountServer) eventLine(ctx context.Context, event securityEvent) (program.Line, error) {
	if err := event.answer.Failure(); err != nil {
		return nil, err
	}

	lines, err := s.process.Output.Of(ctx, event.answer.RequestID)
	if err != nil {
		return nil, err
	}

	found := slices.DeleteFunc(lines, func(line program.Line) bool { return line["event.name"] != event.name })
	if len(found) != 1 {
		return nil, event.answer.Wrong("the request left %d lines %s, expected 1", len(found), event.name)
	}

	return found[0], nil
}

// logsNothingPrivate reads every line: none has an email, a password or a token, and only a security event has the
// address of the caller.
func (s accountServer) logsNothingPrivate(tokens ...string) error {
	lines, err := s.process.Output.Lines()
	if err != nil {
		return err
	}

	private := append(tokens, "@example.com", chosenPassword, replacementPassword, wrongPassword)

	for _, line := range lines {
		text := fmt.Sprint(line)
		if slices.ContainsFunc(private, func(one string) bool { return strings.Contains(text, one) }) {
			return fmt.Errorf("a line holds an email, a password or a token: %s", text)
		}

		if line["client.address"] != nil && !slices.Contains(securityEventNames(), fmt.Sprint(line["event.name"])) {
			return fmt.Errorf("a line that is not a security event holds an address: %s", text)
		}
	}

	return nil
}
