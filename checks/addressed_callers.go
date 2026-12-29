package checks

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

// addressedCaller calls through the proxy of the machine, which says its address.
type addressedCaller struct {
	client  api.Client
	address string
}

func (c addressedCaller) send(ctx context.Context, request api.Request) api.Answer {
	request.Headers = map[string]string{"X-Forwarded-For": c.address}

	return c.client.Send(ctx, request)
}

func (c addressedCaller) sendContact(ctx context.Context, path, contact string) api.Answer {
	return c.send(ctx, api.Request{Method: http.MethodPost, Path: path, Body: "{" + field("contact", contact) + "}"})
}

// onTwoServers starts two servers on the same new database, behind the proxy of the machine.
func onTwoServers(run func(ctx context.Context, one, other api.Client) error) func(context.Context, Witness) error {
	return onTwoServersWith(nil, run)
}

// onTwoServersWith is the same, with more settings.
func onTwoServersWith(
	settings program.Settings, run func(ctx context.Context, one, other api.Client) error,
) func(context.Context, Witness) error {
	return onSQLiteProject(func(ctx context.Context, own project) error {
		own.settings["TRUSTED_PROXIES"] = "127.0.0.1"
		own.settings["REQUESTS_PER_MINUTE"] = "40"
		maps.Copy(own.settings, settings)

		witness := Witness{Program: own.program}

		return onServer(own.settings, func(ctx context.Context, first *program.Server) error {
			return onServer(own.settings, func(ctx context.Context, second *program.Server) error {
				return run(ctx, api.Client{Address: first.Address}, api.Client{Address: second.Address})
			})(ctx, witness)
		})(ctx, witness)
	})
}

func countsWritingsOfAContactTogether(ctx context.Context, server *program.Server) error {
	client := api.Client{Address: server.Address}

	return checkEach(map[string][]string{
		"a phone number": {"+33 6 12 34 56 78", "+33612345678", "+33-6-12-34-56-78", "+33 612 345 678"},
		"an email":       {"Ann@Example.com", "ann@example.com", "ANN@EXAMPLE.COM", " ann@example.com"},
	}, func(contacts []string) error {
		var failures []error

		for number, contact := range contacts[:perHour] {
			// Each time from another address: the route counts the contact alone.
			from := addressedCaller{client, fmt.Sprintf("203.0.113.%d", number+1)}
			failures = append(failures, from.sendContact(ctx, invitations, contact).Is(http.StatusNoContent))
		}

		last := addressedCaller{client, "203.0.113.9"}
		failures = append(
			failures,
			last.sendContact(ctx, invitations, contacts[perHour]).RefusesWith(http.StatusTooManyRequests, "too_many_requests"),
			last.sendContact(ctx, invitations, randomText()+"@example.com").Is(http.StatusNoContent),
		)

		return errors.Join(failures...)
	})
}

func countsAContactForEachAddress(ctx context.Context, server *program.Server) error {
	client := api.Client{Address: server.Address}
	stranger, owner := addressedCaller{client, "203.0.113.1"}, addressedCaller{client, "203.0.113.2"}

	return errors.Join(
		refusesAfterHourlyLimit(func() api.Answer { return stranger.sendContact(ctx, guesses, "ann@example.com") }),
		stranger.sendContact(ctx, guesses, "bob@example.com").Is(http.StatusNoContent),
		owner.sendContact(ctx, guesses, "ann@example.com").Is(http.StatusNoContent),
	)
}

func countsAnIPv6NetworkAsOneAddress(ctx context.Context, server *program.Server) error {
	return limitsAddressesTogether(ctx, server, "2001:db8:1:2:%d::1", "2001:db8:1:3::1")
}

// limitsAddressesTogether writes a number in these addresses: they count together, and the other one does not.
func limitsAddressesTogether(ctx context.Context, server *program.Server, addresses, other string) error {
	client := api.Client{Address: server.Address}
	export := api.Request{Method: http.MethodPost, Path: exports}
	number := 0

	return errors.Join(
		refusesAfterHourlyLimit(func() api.Answer {
			number++

			return addressedCaller{client, fmt.Sprintf(addresses, number)}.send(ctx, export)
		}),
		addressedCaller{client, other}.send(ctx, export).Is(http.StatusNoContent),
	)
}

// refusesAfterHourlyLimit asks as often as the route lets it, then once more.
func refusesAfterHourlyLimit(ask func() api.Answer) error {
	var failures []error

	for range perHour {
		failures = append(failures, ask().Is(http.StatusNoContent))
	}

	return errors.Join(append(failures, ask().RefusesWith(http.StatusTooManyRequests, "too_many_requests"))...)
}

// sharesRequestsPerMinute lets the servers count each other, which they do every 10 seconds.
func sharesRequestsPerMinute(ctx context.Context, witness Witness) error {
	return onTwoServers(func(ctx context.Context, one, other api.Client) error {
		time.Sleep(12 * time.Second)

		return errors.Join(acceptsFromOneCaller(ctx, 20, one), acceptsFromOneCaller(ctx, 20, other))
	})(ctx, witness)
}

// acceptsFromOneCaller sends more requests than expected, at once and in turn to these servers. It asks for two
// callers, because the minute of one can end in the middle.
func acceptsFromOneCaller(ctx context.Context, expected int, servers ...api.Client) error {
	accepted := 0

	for number := range 2 {
		var sent atomic.Int64

		address := fmt.Sprintf("198.51.100.%d", number+1)
		answers := atOnce(4*expected, func() api.Answer {
			from := addressedCaller{servers[int(sent.Add(1))%len(servers)], address}

			return from.send(ctx, api.Request{Method: http.MethodGet, Path: countries + "FR"})
		})

		found, err := countOf(answers, http.StatusOK, http.StatusTooManyRequests)
		if err != nil || found == expected {
			return err
		}

		accepted = found
	}

	return fmt.Errorf("%d requests of one caller were accepted, expected %d", accepted, expected)
}
