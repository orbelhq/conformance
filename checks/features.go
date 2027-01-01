package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

const (
	previews = "/v1/previews"
	quotes   = "/v1/quotes"
	// callerCount is enough to see that a share is about right.
	callerCount = 200
	// featureDelay is the time that a server may take to see a change.
	featureDelay = 2 * time.Second
)

func features() []Check {
	return []Check{
		{Says: "hides an address whose feature nobody opened, or answers with the action that waits",
			Rules: []string{"E13", "E17"}, Step: 4, Run: hidesAFeature},
		{Says: "refuses to start when the two actions of a feature do not receive the same thing",
			Rules: []string{"E13"}, Step: 4,
			Run: refusesFaultyWitness("feature-input", startRefusal{says: []string{"/v1/quotes"}})},
		{Says: "refuses to start when the two actions of a feature do not answer the same thing",
			Rules: []string{"E13"}, Step: 4,
			Run: refusesFaultyWitness("feature-answer", startRefusal{says: []string{"/v1/quotes"}})},
		{Says: "opens every feature on the machine of a developer",
			Rules: []string{"E17"}, Step: 4, Run: onServer(program.Settings{"ENVIRONMENT": "local"}, opensLocally)},
		{Says: "follows a change of a feature on every server, without a new start",
			Rules: []string{"E15", "E13", "L3"}, Step: 4, Run: onSQLiteProject(followsAFeature)},
		{Says: "writes the change of a feature in the logs, and shows its state",
			Rules: []string{"E15"}, Step: 4, Run: onSQLiteProject(logsAFeatureChange)},
		{Says: "refuses a feature or a state that does not exist",
			Rules: []string{"E15", "L7"}, Step: 4, Run: onSQLiteProject(refusesAWrongFeature)},
		{Says: "opens a feature to a stable share of the callers, and keeps them when the share grows",
			Rules: []string{"E16", "E15"}, Step: 4, Run: onSQLiteProject(opensToAPercentage)},
	}
}

func isClosed(ctx context.Context, client api.Client) error {
	return errors.Join(
		isHidden(client.Get(ctx, previews)),
		quotesWith(ctx, client, "old"),
	)
}

func isHidden(answer api.Answer) error {
	return answer.RefusesWith(http.StatusNotFound, "route_not_found")
}

func isPublic(ctx context.Context, client api.Client) error {
	return errors.Join(client.Get(ctx, previews).Is(http.StatusOK), quotesWith(ctx, client, "new"))
}

func quotesWith(ctx context.Context, client api.Client, version string) error {
	answer := client.Get(ctx, quotes)

	var quote struct{ Version string }
	if err := answer.Read(http.StatusOK, &quote); err != nil {
		return err
	}

	if quote.Version != version {
		return answer.Wrong("expected the %s version", version)
	}

	return nil
}

func hidesAFeature(ctx context.Context, witness Witness) error {
	return onSQLiteProject(onProjectServer(isClosed))(ctx, witness)
}

func opensLocally(ctx context.Context, server *program.Server) error {
	return isPublic(ctx, api.Client{Address: server.Address})
}

// followsAFeature asks both servers before each change: a core that keeps the first state for ever fails.
func followsAFeature(ctx context.Context, own project) error {
	own.settings["TRUSTED_PROXIES"] = "none"

	return onServer(own.settings, func(ctx context.Context, first *program.Server) error {
		return onServer(own.settings, func(ctx context.Context, second *program.Server) error {
			clients := map[string]api.Client{
				"first server":  {Address: first.Address},
				"second server": {Address: second.Address},
			}

			hidden := func(client api.Client) error { return isClosed(ctx, client) }
			open := func(client api.Client) error { return isPublic(ctx, client) }

			return errors.Join(
				checkEach(clients, hidden),
				own.changeFeature(ctx, program.OpenPreview), checkEach(clients, open),
				own.changeFeature(ctx, program.ClosePreview), checkEach(clients, hidden),
			)
		})(ctx, Witness{Program: own.program})
	})(ctx, Witness{Program: own.program})
}

// changeFeature a feature, and waits until every server must see it.
func (p project) changeFeature(ctx context.Context, command program.Command) error {
	err := p.succeeds(ctx, command)

	time.Sleep(featureDelay)

	return err
}

func logsAFeatureChange(ctx context.Context, own project) error {
	if err := own.succeeds(ctx, program.Migrate); err != nil {
		return err
	}

	changed, err := own.program.Run(ctx, own.settings, program.OpenPreviewToTen)
	if err != nil {
		return err
	}

	if !strings.Contains(changed.Text, `"preview"`) || !strings.Contains(changed.Text, `"10%"`) {
		return fmt.Errorf("no log says that preview is at 10%%: %.800s", changed.Text)
	}

	shown, err := own.program.Run(ctx, own.settings, program.ShowFeatures)
	if err == nil && (!strings.Contains(shown.Text, "preview") || !strings.Contains(shown.Text, "10%")) {
		err = fmt.Errorf("the list does not show that preview is at 10%%: %.800s", shown.Text)
	}

	return err
}

func refusesAWrongFeature(ctx context.Context, own project) error {
	return errors.Join(
		own.succeeds(ctx, program.Migrate),
		own.refuses(ctx, "preview", program.OpenUnknown),
		own.refuses(ctx, "maybe", program.MisspellPreview),
	)
}

// opensToAPercentage is a proxy for many callers: each one has its own address.
func opensToAPercentage(ctx context.Context, own project) error {
	own.settings["TRUSTED_PROXIES"] = "127.0.0.1"

	return onServer(own.settings, func(ctx context.Context, server *program.Server) error {
		client := api.Client{Address: server.Address}

		openErr := own.changeFeature(ctx, program.OpenPreviewToTen)
		ten, tenErr := addressesWithFeature(ctx, client)
		again, againErr := addressesWithFeature(ctx, client)
		growErr := own.changeFeature(ctx, program.OpenPreviewToTwenty)
		twenty, twentyErr := addressesWithFeature(ctx, client)

		if err := errors.Join(openErr, tenErr, againErr, growErr, twentyErr); err != nil {
			return err
		}

		if !slices.Equal(ten, again) {
			return fmt.Errorf("the same callers do not have the same answer: %v, then %v", ten, again)
		}

		return growsFromTenToTwentyPercent(ten, twenty)
	})(ctx, Witness{Program: own.program})
}

func growsFromTenToTwentyPercent(ten, twenty []string) error {
	for _, caller := range ten {
		if !slices.Contains(twenty, caller) {
			return fmt.Errorf("%s had the feature at 10%%, and lost it at 20%%", caller)
		}
	}

	if len(ten) < 5 || len(ten) > 40 || len(twenty) <= len(ten) || len(twenty) > 70 {
		return fmt.Errorf(
			"%d then %d callers of %d have the feature, expected about 20 then 40", len(ten), len(twenty), callerCount,
		)
	}

	return nil
}

// addressesWithFeature gives the callers for whom the address exists.
func addressesWithFeature(ctx context.Context, client api.Client) ([]string, error) {
	var (
		found    []string
		failures []error
	)

	for number := range callerCount {
		caller := fmt.Sprintf("203.0.113.%d", number+1)
		request := api.Request{Method: http.MethodGet, Path: previews, Headers: map[string]string{"X-Forwarded-For": caller}}

		answer := client.Send(ctx, request)
		if answer.Is(http.StatusOK) == nil {
			found = append(found, caller)
		} else {
			failures = append(failures, isHidden(answer))
		}
	}

	return found, errors.Join(failures...)
}
