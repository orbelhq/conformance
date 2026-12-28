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
	// askers is enough to see that a share is about right.
	askers = 200
	// followed is the time that a server may take to see a change.
	followed = 2 * time.Second
)

func features() []Check {
	return []Check{
		{Says: "hides an address whose feature nobody opened, or answers with the action that waits", Rules: []string{"E13", "E17"}, Step: 4, Run: hidesAFeature},
		{Says: "opens every feature on the machine of a developer", Rules: []string{"E17"}, Step: 4, Run: onServer(program.Settings{"ENVIRONMENT": "local"}, opensLocally)},
		{Says: "follows a change of a feature on every server, without a new start", Rules: []string{"E15", "E13", "L3"}, Step: 4, Run: onFile(followsAFeature)},
		{Says: "writes the change of a feature in the logs, and shows its state", Rules: []string{"E15"}, Step: 4, Run: onFile(writesAFeature)},
		{Says: "refuses a feature or a state that does not exist", Rules: []string{"E15", "L7"}, Step: 4, Run: onFile(refusesAWrongFeature)},
		{Says: "opens a feature to a stable share of the callers, and keeps them when the share grows", Rules: []string{"E16", "E15"}, Step: 4, Run: onFile(opensToAShare)},
	}
}

func isClosed(ctx context.Context, client api.Client) error {
	return errors.Join(
		client.Get(ctx, previews).RefusesWith(http.StatusNotFound, "route_not_found"),
		quotesWith(ctx, client, "old"),
	)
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

func hidesAFeature(ctx context.Context, bench Bench) error {
	return onFile(func(ctx context.Context, own project) error {
		return onServer(own.settings, func(ctx context.Context, server *program.Server) error {
			return isClosed(ctx, api.Client{Address: server.Address})
		})(ctx, Bench{Program: own.program})
	})(ctx, bench)
}

func opensLocally(ctx context.Context, server *program.Server) error {
	return isPublic(ctx, api.Client{Address: server.Address})
}

// followsAFeature asks both servers before each change: a core that keeps the first state for ever fails.
func followsAFeature(ctx context.Context, own project) error {
	own.settings["TRUSTED_PROXIES"] = "none"

	return onServer(own.settings, func(ctx context.Context, first *program.Server) error {
		return onServer(own.settings, func(ctx context.Context, second *program.Server) error {
			clients := map[string]api.Client{"first server": {Address: first.Address}, "second server": {Address: second.Address}}

			hidden := func(client api.Client) error { return isClosed(ctx, client) }
			open := func(client api.Client) error { return isPublic(ctx, client) }

			return errors.Join(
				each(clients, hidden),
				own.changes(ctx, program.OpenPreview), each(clients, open),
				own.changes(ctx, program.ClosePreview), each(clients, hidden),
			)
		})(ctx, Bench{Program: own.program})
	})(ctx, Bench{Program: own.program})
}

// changes a feature, and waits until every server must see it.
func (p project) changes(ctx context.Context, word program.Word) error {
	err := p.does(ctx, word)

	time.Sleep(followed)

	return err
}

func writesAFeature(ctx context.Context, own project) error {
	if err := own.does(ctx, program.Migrate); err != nil {
		return err
	}

	changed, err := own.program.Do(ctx, own.settings, program.OpenPreviewToTen)
	if err != nil {
		return err
	}

	if !strings.Contains(changed.Text, `"preview"`) || !strings.Contains(changed.Text, `"10%"`) {
		return fmt.Errorf("no log says that preview is at 10%%: %.800s", changed.Text)
	}

	shown, err := own.program.Do(ctx, own.settings, program.ShowFeatures)
	if err == nil && (!strings.Contains(shown.Text, "preview") || !strings.Contains(shown.Text, "10%")) {
		err = fmt.Errorf("the list does not show that preview is at 10%%: %.800s", shown.Text)
	}

	return err
}

func refusesAWrongFeature(ctx context.Context, own project) error {
	return errors.Join(
		own.does(ctx, program.Migrate),
		own.refuses(ctx, "preview", program.OpenUnknown),
		own.refuses(ctx, "maybe", program.MisspellPreview),
	)
}

// opensToAShare is a proxy for many callers: each one has its own address.
func opensToAShare(ctx context.Context, own project) error {
	own.settings["TRUSTED_PROXIES"] = "127.0.0.1"

	return onServer(own.settings, func(ctx context.Context, server *program.Server) error {
		client := api.Client{Address: server.Address}

		if err := own.changes(ctx, program.OpenPreviewToTen); err != nil {
			return err
		}

		ten, again := reached(ctx, client), reached(ctx, client)
		if !slices.Equal(ten, again) {
			return fmt.Errorf("the same callers do not have the same answer: %v, then %v", ten, again)
		}

		if err := own.changes(ctx, program.OpenPreviewToTwenty); err != nil {
			return err
		}

		twenty := reached(ctx, client)
		for _, caller := range ten {
			if !slices.Contains(twenty, caller) {
				return fmt.Errorf("%s had the feature at 10%%, and lost it at 20%%", caller)
			}
		}

		if len(ten) < 5 || len(ten) > 40 || len(twenty) <= len(ten) || len(twenty) > 70 {
			return fmt.Errorf("%d then %d callers of %d have the feature, expected about 20 then 40", len(ten), len(twenty), askers)
		}

		return nil
	})(ctx, Bench{Program: own.program})
}

// reached gives the callers for whom the address exists.
func reached(ctx context.Context, client api.Client) []string {
	var found []string

	for number := range askers {
		caller := fmt.Sprintf("203.0.113.%d", number+1)
		request := api.Request{Method: http.MethodGet, Path: previews, Headers: map[string]string{"X-Forwarded-For": caller}}

		if client.Send(ctx, request).Is(http.StatusOK) == nil {
			found = append(found, caller)
		}
	}

	return found
}
