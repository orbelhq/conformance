package checks

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"sync"

	"github.com/orbelhq/conformance/api"
)

type parcelView struct {
	ID             string     `json:"id"`
	TrackingNumber string     `json:"trackingNumber"`
	Sender         string     `json:"sender"`
	Label          string     `json:"label"`
	Priority       int        `json:"priority"`
	Grams          int        `json:"grams"`
	Status         string     `json:"status"`
	Insurance      *insurance `json:"insurance"`
	Floor          *int       `json:"floor"`
	Lines          []line     `json:"lines"`
	RegisteredAt   string     `json:"registeredAt"`
}

type insurance struct {
	Amount   int    `json:"amount"`
	Currency string `json:"currency"`
}

type line struct {
	Item     string `json:"item"`
	Quantity int    `json:"quantity"`
}

// parcelBody is a right parcel, with a number that no other one has.
func parcelBody(more ...string) string {
	fields := append([]string{field("trackingNumber", randomText()), field("sender", "Ada")}, more...)

	return objectOf(fields...)
}

func randomText() string {
	return rand.Text()[:10]
}

// register creates a parcel, and gives its address with it.
func register(ctx context.Context, client api.Client, more ...string) (string, parcelView, error) {
	var parcel parcelView

	err := client.Post(ctx, parcels, parcelBody(append(more, field("label", "Books"))...)).
		Read(http.StatusCreated, &parcel)

	return parcels + "/" + parcel.ID, parcel, err
}

func readParcel(ctx context.Context, client api.Client, address string) (parcelView, error) {
	var parcel parcelView

	err := client.Get(ctx, address).Read(http.StatusOK, &parcel)

	return parcel, err
}

// atOnce asks the same thing several times at the same moment.
func atOnce[Answer any](times int, ask func() Answer) []Answer {
	return eachAtOnce(times, func(int) Answer { return ask() })
}

// eachAtOnce is the same, and gives its number to each call, from 0.
func eachAtOnce[Answer any](times int, ask func(number int) Answer) []Answer {
	answers := make([]Answer, times)

	var all sync.WaitGroup

	for number := range times {
		all.Go(func() { answers[number] = ask(number) })
	}

	all.Wait()

	return answers
}

// countOf says how many answers have this status, and refuses any status that is not one of the expected ones.
func countOf(answers []api.Answer, status int, others ...int) (int, error) {
	found := 0

	var wrong error

	for _, answer := range answers {
		if answer.Is(status) == nil {
			found++

			continue
		}

		if !isOneOf(answer, others) {
			wrong = errors.Join(wrong, answer.Failure(), answer.Wrong("the status is %d", answer.Status))
		}
	}

	return found, wrong
}

// checkEachWithStatus checks the answers that have this status, such as the refusals of a request that was sent twice.
func checkEachWithStatus(answers []api.Answer, status int, check func(api.Answer) error) error {
	var failures []error

	for _, answer := range answers {
		if answer.Status == status {
			failures = append(failures, check(answer))
		}
	}

	return errors.Join(failures...)
}

func isOneOf(answer api.Answer, statuses []int) bool {
	for _, status := range statuses {
		if answer.Is(status) == nil {
			return true
		}
	}

	return false
}
