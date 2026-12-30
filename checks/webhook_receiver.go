package checks

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"time"
)

// delivery is a webhook that arrived, and when.
type delivery struct {
	id        string
	timestamp string
	signature string
	body      string
	at        time.Time
}

// webhookReceiver is the service of somebody else, to which the project sends webhooks. Each path is one subscriber.
type webhookReceiver struct {
	server     *httptest.Server
	mutex      sync.Mutex
	deliveries map[string][]delivery
}

// startWebhookReceiver answers 204, except on the paths that have their own answer.
func startWebhookReceiver(answers map[string]http.HandlerFunc) *webhookReceiver {
	receiver := &webhookReceiver{deliveries: map[string][]delivery{}}
	receiver.server = httptest.NewServer(http.HandlerFunc(func(answer http.ResponseWriter, request *http.Request) {
		if err := receiver.keep(request); err != nil || request.Method != http.MethodPost {
			answer.WriteHeader(http.StatusBadRequest)

			return
		}

		if own, isKnown := answers[request.URL.Path]; isKnown {
			own(answer, request)

			return
		}

		answer.WriteHeader(http.StatusNoContent)
	}))

	return receiver
}

func (r *webhookReceiver) keep(request *http.Request) error {
	at := time.Now()

	body, err := io.ReadAll(request.Body)
	if err != nil {
		return err
	}

	r.mutex.Lock()
	defer r.mutex.Unlock()

	r.deliveries[request.URL.Path] = append(r.deliveries[request.URL.Path], delivery{
		request.Header.Get("Webhook-Id"), request.Header.Get("Webhook-Timestamp"),
		request.Header.Get("Webhook-Signature"), string(body), at,
	})

	return nil
}

func (r *webhookReceiver) host() string {
	return strings.TrimPrefix(r.server.URL, "http://")
}

func (r *webhookReceiver) receivedOn(path string) []delivery {
	r.mutex.Lock()
	defer r.mutex.Unlock()

	return append([]delivery{}, r.deliveries[path]...)
}

// waitFor gives the webhooks of a path, once there are as many as expected.
func (r *webhookReceiver) waitFor(ctx context.Context, path string, count int) ([]delivery, error) {
	var received []delivery

	err := askUntilRight(ctx, func() error {
		received = r.receivedOn(path)
		if len(received) < count {
			return fmt.Errorf("%s received %d webhooks, expected %d", path, len(received), count)
		}

		return nil
	})

	return received, err
}

// hasReceived says whether a path received exactly this count of webhooks.
func (r *webhookReceiver) hasReceived(path string, count int) error {
	if received := len(r.receivedOn(path)); received != count {
		return fmt.Errorf("%s received %d webhooks, expected %d", path, received, count)
	}

	return nil
}

// failsOnce gives this status to the first webhook, then 204. It says after how many seconds the
// sender may come back, unless this count is 0.
func failsOnce(status, seconds int) http.HandlerFunc {
	var first sync.Once

	return func(answer http.ResponseWriter, _ *http.Request) {
		given := http.StatusNoContent

		first.Do(func() {
			given = status

			if seconds > 0 {
				answer.Header().Set("Retry-After", strconv.Itoa(seconds))
			}
		})
		answer.WriteHeader(given)
	}
}

// answersAlways gives this status each time. The sender may come back after one second.
func answersAlways(status int) http.HandlerFunc {
	return func(answer http.ResponseWriter, _ *http.Request) {
		answer.Header().Set("Retry-After", "1")
		answer.WriteHeader(status)
	}
}
