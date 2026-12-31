package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/orbelhq/conformance/program"
)

// mfaResets checks what the team does for a user who lost the app.
func mfaResets() []Check {
	return []Check{
		{Says: "gives no code of the team for a user who does not exist",
			Rules: []string{"J64"}, Step: 11, Run: onMFAServer(resetsNobody)},
		{Says: "logs whose app the team removed, without the code",
			Rules: []string{"O12"}, Step: 11, Run: onMFAServer(logsAnMFAReset)},
	}
}

func resetsNobody(ctx context.Context, server authServer) error {
	answer := server.askToResetMFA(ctx, program.UnknownUser)
	problem, err := answer.Problem(http.StatusNotFound)

	return errors.Join(
		err, answer.RefusesWith(http.StatusNotFound, "user_not_found"),
		server.refuses(ctx, problem.Detail, program.ResetMFAOfUnknownUser),
	)
}

func logsAnMFAReset(ctx context.Context, server authServer) error {
	_, id, err := server.createTeammate(ctx)
	if err != nil {
		return err
	}

	answer := server.askToResetMFA(ctx, id)
	code, err := textOf(answer, http.StatusOK, "enrollmentCode")
	line, lineErr := accountServer{server.projectServer}.eventLine(ctx, securityEvent{answer, "user_mfa_reset", "info"})

	if err = errors.Join(err, lineErr); err != nil {
		return err
	}

	if line["level"] != "info" || line["user.target.id"] != id {
		err = fmt.Errorf("expected the level info, and user.target.id %s: %v", id, line)
	}

	if strings.Contains(server.process.Output.Text(), code) {
		err = errors.Join(err, errors.New("the logs hold the code of the team"))
	}

	return err
}
