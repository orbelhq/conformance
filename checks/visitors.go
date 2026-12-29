package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

// visitor calls through the proxy of the machine, which says its address.
type visitor struct {
	client  api.Client
	address string
}

func (v visitor) asks(ctx context.Context, request api.Request) api.Answer {
	request.Headers = map[string]string{"X-Forwarded-For": v.address}

	return v.client.Send(ctx, request)
}

func (v visitor) writes(ctx context.Context, path, contact string) api.Answer {
	return v.asks(ctx, api.Request{Method: http.MethodPost, Path: path, Body: "{" + field("contact", contact) + "}"})
}

// onTwoServers starts two servers on the same new database, behind the proxy of the machine.
func onTwoServers(run func(ctx context.Context, one, other api.Client) error) func(context.Context, Bench) error {
	return onFile(func(ctx context.Context, own project) error {
		own.settings["TRUSTED_PROXIES"] = "127.0.0.1"
		own.settings["REQUESTS_PER_MINUTE"] = "40"
		bench := Bench{Program: own.program}

		return onServer(own.settings, func(ctx context.Context, first *program.Server) error {
			return onServer(own.settings, func(ctx context.Context, second *program.Server) error {
				return run(ctx, api.Client{Address: first.Address}, api.Client{Address: second.Address})
			})(ctx, bench)
		})(ctx, bench)
	})
}

func countsTheValue(ctx context.Context, server *program.Server) error {
	client := api.Client{Address: server.Address}

	return each(map[string][]string{
		"a phone number": {"+33 6 12 34 56 78", "+33612345678", "+33-6-12-34-56-78", "+33 612 345 678"},
		"an email":       {"Ann@Example.com", "ann@example.com", "ANN@EXAMPLE.COM", " ann@example.com"},
	}, func(contacts []string) error {
		var failures []error

		for number, contact := range contacts[:perHour] {
			// Each time from another address: the route counts the contact alone.
			from := visitor{client, fmt.Sprintf("203.0.113.%d", number+1)}
			failures = append(failures, from.writes(ctx, invitations, contact).Is(http.StatusNoContent))
		}

		last := visitor{client, "203.0.113.9"}
		failures = append(
			failures,
			last.writes(ctx, invitations, contacts[perHour]).RefusesWith(http.StatusTooManyRequests, "too_many_requests"),
			last.writes(ctx, invitations, newNumber()+"@example.com").Is(http.StatusNoContent),
		)

		return errors.Join(failures...)
	})
}

func countsTheCouple(ctx context.Context, server *program.Server) error {
	client := api.Client{Address: server.Address}
	stranger, owner := visitor{client, "203.0.113.1"}, visitor{client, "203.0.113.2"}

	return errors.Join(
		isLimited(func() api.Answer { return stranger.writes(ctx, guesses, "ann@example.com") }),
		stranger.writes(ctx, guesses, "bob@example.com").Is(http.StatusNoContent),
		owner.writes(ctx, guesses, "ann@example.com").Is(http.StatusNoContent),
	)
}

func countsANetwork(ctx context.Context, server *program.Server) error {
	return countsAsOne(ctx, server, "2001:db8:1:2:%d::1", "2001:db8:1:3::1")
}

// countsAsOne writes a number in these addresses: they count together, and the other one does not.
func countsAsOne(ctx context.Context, server *program.Server, addresses, other string) error {
	client := api.Client{Address: server.Address}
	export := api.Request{Method: http.MethodPost, Path: exports}
	number := 0

	return errors.Join(
		isLimited(func() api.Answer {
			number++

			return visitor{client, fmt.Sprintf(addresses, number)}.asks(ctx, export)
		}),
		visitor{client, other}.asks(ctx, export).Is(http.StatusNoContent),
	)
}

// isLimited asks as often as the route lets it, then once more.
func isLimited(ask func() api.Answer) error {
	var failures []error

	for range perHour {
		failures = append(failures, ask().Is(http.StatusNoContent))
	}

	return errors.Join(append(failures, ask().RefusesWith(http.StatusTooManyRequests, "too_many_requests"))...)
}

// sharesTheUsualLimit lets the servers count each other, which they do every 10 seconds.
func sharesTheUsualLimit(ctx context.Context, bench Bench) error {
	return onTwoServers(func(ctx context.Context, one, other api.Client) error {
		time.Sleep(12 * time.Second)

		return errors.Join(acceptsHalf(ctx, one), acceptsHalf(ctx, other))
	})(ctx, bench)
}

// acceptsHalf asks for two visitors, because the minute of one can end in the middle. A server that shares nothing
// never accepts only 20 requests.
func acceptsHalf(ctx context.Context, client api.Client) error {
	const half = 20

	accepted := 0

	for number := range 2 {
		from := visitor{client, fmt.Sprintf("198.51.100.%d", number+1)}
		answers := atOnce(4*half, func() api.Answer {
			return from.asks(ctx, api.Request{Method: http.MethodGet, Path: countries + "FR"})
		})

		found, err := countOf(answers, http.StatusOK, http.StatusTooManyRequests)
		if err != nil || found == half {
			return err
		}

		accepted = found
	}

	return fmt.Errorf("one server of two accepted %d requests, expected %d", accepted, half)
}
