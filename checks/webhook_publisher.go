package checks

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"strings"

	"github.com/orbelhq/conformance/api"
)

// webhookPublisher is a server of the witness that sends webhooks to its subscribers. Its worker starts when a check
// asks.
type webhookPublisher struct {
	project project
	client  api.Client
}

type subscriberView struct {
	ID       string `json:"id"`
	IsActive bool   `json:"isActive"`
}

const subscribers = "/v1/subscribers"

// onPublisher gives a check the witness that sends webhooks. It may call these private services.
func onPublisher(
	run func(context.Context, webhookPublisher) error,
	services ...string,
) func(context.Context, project) error {
	return func(ctx context.Context, own project) error {
		maps.Copy(own.settings, webhookSecrets())
		own.settings["ALLOWED_PRIVATE_HOSTS"] = strings.Join(services, ",")

		return onProjectServer(func(ctx context.Context, client api.Client) error {
			return run(ctx, webhookPublisher{own, client})
		})(ctx, own)
	}
}

func onPublisherWithReceiver(
	answers map[string]http.HandlerFunc,
	run func(context.Context, webhookPublisher, *webhookReceiver) error,
) func(context.Context, project) error {
	return func(ctx context.Context, own project) error {
		receiver := startWebhookReceiver(answers)
		defer receiver.server.Close()

		return onPublisher(func(ctx context.Context, publisher webhookPublisher) error {
			return run(ctx, publisher, receiver)
		}, receiver.host())(ctx, own)
	}
}

// subscribe gives the identifier of a subscriber that receives its webhooks at this address.
func (p webhookPublisher) subscribe(ctx context.Context, url string) (string, error) {
	var added subscriberView

	err := p.client.Post(ctx, subscribers, "{"+field("url", url)+"}").Read(http.StatusCreated, &added)

	return added.ID, err
}

func (p webhookPublisher) announce(ctx context.Context, text string) api.Answer {
	return p.client.Post(ctx, "/v1/announcements", "{"+field("text", text)+"}")
}

func (p webhookPublisher) announceAndRefuse(ctx context.Context, text string) error {
	return p.client.Post(ctx, "/v1/announcements", "{"+field("text", text)+`,"isRefused":true}`).
		RefusesWith(http.StatusConflict, "announcement_refused")
}

func (p webhookPublisher) isNoLongerActive(ctx context.Context, subscriber string) error {
	var found subscriberView

	answer := p.client.Get(ctx, subscribers+"/"+subscriber)

	err := answer.Read(http.StatusOK, &found)
	if err == nil && found.IsActive {
		err = answer.Wrong("the project did not learn that the subscriber is gone")
	}

	return err
}

// whileWorkerRuns starts the worker of the project for the time of a check.
func (p webhookPublisher) whileWorkerRuns(ctx context.Context, run func() error) error {
	worker, err := p.project.program.StartWorker(ctx, p.project.settings)
	if err != nil {
		return err
	}

	err = run()
	if err != nil {
		err = fmt.Errorf("%w; the worker said: %s", err, worker.Output.Excerpt())
	}

	return errors.Join(err, worker.Kill())
}

// subscribeAll adds subscribers at these paths of the receiver.
func (p webhookPublisher) subscribeAll(ctx context.Context, receiver *webhookReceiver, paths ...string) error {
	for _, path := range paths {
		if _, err := p.subscribe(ctx, receiver.server.URL+path); err != nil {
			return err
		}
	}

	return nil
}
