package checks

import (
	"context"
	"errors"
	"net/http"

	"github.com/orbelhq/conformance/api"
)

// projectSignIns checks the sign ins that the project writes by itself, beside those of the package.
func projectSignIns() []Check {
	return []Check{
		{Says: "asks for the second proof after a sign in that the project wrote, unless its route says withoutMfa",
			Rules: []string{"J31"}, Step: 11, Run: onMFAServer(exemptsOnlyTheRouteOfTheBadge)},
	}
}

func exemptsOnlyTheRouteOfTheBadge(ctx context.Context, server authServer) error {
	teammate, id, err := server.createTeammate(ctx)
	if err != nil {
		return err
	}

	signIn := func(address string) api.Answer {
		return server.client.Post(ctx, address, objectOf(field("userId", id)))
	}

	withBadge, err := teammate.withTokenOf(signIn(badgeSessions))
	if err = errors.Join(err, withBadge.isSignedInBy(ctx, "badge")); err != nil {
		return err
	}

	added, err := server.addFirstApp(ctx, teammate)
	if err != nil {
		return err
	}

	waiting, err := readWaitingSignIn(signIn("/v1/pin-pad-sessions"), "totp")
	if err != nil {
		return err
	}

	return errors.Join(
		signIn(badgeSessions).Is(http.StatusCreated),
		server.giveSecondProof(ctx, waiting, added.app.RecoveryCodes[0]).Is(http.StatusCreated),
	)
}
