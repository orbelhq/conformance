package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

// previewGreetings is behind the feature `preview`, for signed in users.
const previewGreetings = "/v1/preview-greetings"

func userFeatures() []Check {
	behindAProxy := program.Settings{"TRUSTED_PROXIES": "127.0.0.1"}

	return []Check{
		{Says: "opens a feature to the callers whom a guard of the project lets in, and hides it from the others",
			Rules: []string{"E15"}, Step: 6, Run: onAccountServer(nil, withMember(opensAFeatureToTheTeam))},
		{Says: "gives a signed in user the same answer from each address and each session, when a feature is open to a share",
			Rules: []string{"E16"}, Step: 6, Run: onAccountServer(behindAProxy, withMember(keepsTheAnswerOfAUser))},
	}
}

func opensAFeatureToTheTeam(ctx context.Context, server accountServer, member user) error {
	teammate, err := server.createSignedInUser(ctx, teammateEmail, program.CreateTeammate)
	if err != nil {
		return err
	}

	return errors.Join(
		isHidden(teammate.greet(ctx, previewGreetings)),
		server.changeFeature(ctx, program.OpenPreviewToTeam),
		teammate.greet(ctx, previewGreetings).Is(http.StatusNoContent),
		isHidden(member.greet(ctx, previewGreetings)),
		server.changeFeature(ctx, program.ClosePreview),
		isHidden(teammate.greet(ctx, previewGreetings)),
	)
}

// keepsTheAnswerOfAUser opens each session from its own address. A core that counts the addresses or the sessions gives
// both answers, unless chance puts them all on one side.
func keepsTheAnswerOfAUser(ctx context.Context, server accountServer, member user) error {
	const places = 8

	if err := server.changeFeature(ctx, program.OpenPreviewToHalf); err != nil {
		return err
	}

	answers := make([]api.Answer, 0, places)

	for number := range places {
		address := fmt.Sprintf("203.0.113.%d", number+1)

		signedIn, err := member.withTokenOf(member.signInFrom(ctx, address))
		if err != nil {
			return err
		}

		answers = append(answers, addressedCaller{server.client, address}.send(ctx, api.Request{
			Method: http.MethodPost, Path: previewGreetings, Headers: signedIn.authorization(),
		}))
	}

	open, err := countOf(answers, http.StatusNoContent, http.StatusNotFound)
	if err == nil && open != 0 && open != places {
		err = fmt.Errorf("the same user has the feature in %d places out of %d", open, places)
	}

	return errors.Join(err, checkEachWithStatus(answers, http.StatusNotFound, isHidden))
}
