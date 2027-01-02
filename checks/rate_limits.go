package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

const (
	invitations = "/v1/invitations"
	guesses     = "/v1/guesses"
	exports     = "/v1/exports"

	// perHour is the limit that these three routes write.
	perHour = 3
	// perMinute is no other number of an answer: a check can look for what remains of it.
	perMinute = 37

	longestMinute = 60
)

func rateLimits() []Check {
	behindAProxy := program.Settings{"TRUSTED_PROXIES": "127.0.0.1"}

	return []Check{
		{Says: "refuses what is over REQUESTS_PER_MINUTE, and says when to come back",
			Rules: []string{"H18", "H22", "H25", "P15"}, Step: 6, Run: refusesTooMany},
		{Says: "refuses to start when REQUESTS_PER_MINUTE is not a number",
			Rules: []string{"H18", "P2"}, Step: 6, Run: refusesEachWith(misplacedValue, "REQUESTS_PER_MINUTE")},
		{Says: "says the limits and what remains", Rules: []string{"H22"}, Step: 6, Run: saysWhatRemains},
		{Says: "holds the limit of a route for all the servers together",
			Rules: []string{"H19"}, Step: 6, Run: holdsForAllTheServers},
		{Says: "shares REQUESTS_PER_MINUTE between the servers that run",
			Rules: []string{"H18"}, Step: 6, Run: sharesRequestsPerMinute},
		{Says: "counts together the two ways to write a phone number or an email",
			Rules: []string{"H20", "H21"}, Step: 6, Run: onNewSQLiteServer(behindAProxy, countsWritingsOfAContactTogether)},
		{Says: "counts a field with an address when the route says both",
			Rules: []string{"H20"}, Step: 6, Run: onNewSQLiteServer(behindAProxy, countsAContactForEachAddress)},
		{Says: "counts an IPv6 network as one address",
			Rules: []string{"H23"}, Step: 6, Run: onNewSQLiteServer(behindAProxy, countsAnIPv6NetworkAsOneAddress)},
		{Says: "refuses to start with a limit on a name that nobody sends",
			Rules: []string{"H20"}, Step: 6, Run: refusesFaultyWitness("limit-name", startRefusal{says: []string{"colour"}})},
		{Says: "refuses to start with a limit that is not well written",
			Rules: []string{"H20"}, Step: 6,
			Run: refusesFaultyWitness("limit-text", startRefusal{says: []string{"ten per hour"}})},
	}
}

func refusesTooMany(ctx context.Context, witness Witness) error {
	return onNewSQLiteServer(
		program.Settings{"REQUESTS_PER_MINUTE": strconv.Itoa(perMinute)},
		func(ctx context.Context, server *program.Server) error {
			return acceptsRequestsPerMinute(ctx, api.Client{Address: server.Address})
		},
	)(ctx, witness)
}

func acceptsRequestsPerMinute(ctx context.Context, client api.Client) error {
	if err := awaitLongEnoughMinute(ctx); err != nil {
		return err
	}

	return acceptsRequestsOfThisMinute(ctx, client)
}

func acceptsRequestsOfThisMinute(ctx context.Context, client api.Client) error {
	answers := atOnce(3*perMinute, func() api.Answer { return client.Get(ctx, countries+"FR") })

	accepted, err := countOf(answers, http.StatusOK, http.StatusTooManyRequests)
	if err != nil {
		return err
	}

	if accepted != perMinute {
		return fmt.Errorf("%d requests were accepted, expected %d", accepted, perMinute)
	}

	refused := slices.IndexFunc(answers, func(one api.Answer) bool { return one.Status == http.StatusTooManyRequests })

	return saysWhenToComeBack(answers[refused])
}

// awaitLongEnoughMinute waits for the next minute when this one ends soon: each one gives the whole limit again.
// The margin is for a server that reads the time with less precision: its minute changes a little later.
func awaitLongEnoughMinute(ctx context.Context) error {
	const enough, margin = 10 * time.Second, time.Second

	now := time.Now()

	next := now.Truncate(time.Minute).Add(time.Minute)
	if next.Sub(now) >= enough {
		return nil
	}

	return sleep(ctx, next.Sub(now)+margin)
}

func saysWhenToComeBack(refused api.Answer) error {
	if err := refused.RefusesWith(http.StatusTooManyRequests, "too_many_requests"); err != nil {
		return err
	}

	seconds, err := strconv.Atoi(refused.Headers.Get("Retry-After"))
	if err != nil || seconds < 1 || seconds > longestMinute {
		return refused.Wrong("Retry-After is %q, expected 1 to 60 seconds", refused.Headers.Get("Retry-After"))
	}

	return nil
}

func saysWhatRemains(ctx context.Context, witness Witness) error {
	return onNewSQLiteServer(
		program.Settings{"REQUESTS_PER_MINUTE": strconv.Itoa(perMinute)},
		func(ctx context.Context, server *program.Server) error {
			client := api.Client{Address: server.Address}

			waited := awaitLongEnoughMinute(ctx)

			first := client.Post(ctx, exports, "")
			err := errors.Join(
				waited,
				first.Is(http.StatusNoContent),
				writesNumber(first, "RateLimit-Policy", perMinute),
				writesNumber(first, "RateLimit-Policy", perHour),
				writesNumber(first, "RateLimit", perMinute-1),
				writesNumber(first, "RateLimit", perHour-1),
			)

			second := client.Post(ctx, exports, "")
			hidden := client.Post(ctx, invitations, `{"contact":"ann@example.com"}`)

			// What remains for this contact would tell a stranger what somebody else does.
			if limits := strings.Count(hidden.Headers.Get("RateLimit"), ",") + 1; limits != 1 {
				err = errors.Join(
					err,
					hidden.Wrong("RateLimit is %q, expected the usual limit alone", hidden.Headers.Get("RateLimit")),
				)
			}

			return errors.Join(
				err,
				writesNumber(second, "RateLimit", perHour-2),
				hidden.Is(http.StatusNoContent),
				writesNumber(hidden, "RateLimit", perMinute-3),
			)
		},
	)(ctx, witness)
}

// writesNumber does not read the fields of the header: their names are not in an RFC yet.
func writesNumber(answer api.Answer, header string, number int) error {
	written := answer.Headers.Get(header)
	if !regexp.MustCompile(fmt.Sprintf(`\b%d\b`, number)).MatchString(written) {
		return answer.Wrong("%s is %q, expected %d in it", header, written, number)
	}

	return nil
}

func holdsForAllTheServers(ctx context.Context, witness Witness) error {
	return onTwoServers(exportTogether)(ctx, witness)
}

// exportTogether spends the hourly limit of the route on two servers.
func exportTogether(ctx context.Context, one, other api.Client) error {
	answers := []api.Answer{one.Post(ctx, exports, ""), other.Post(ctx, exports, ""), one.Post(ctx, exports, "")}

	_, err := countOf(answers, http.StatusNoContent)

	return errors.Join(
		err,
		one.Post(ctx, exports, "").RefusesWith(http.StatusTooManyRequests, "too_many_requests"),
		other.Post(ctx, exports, "").RefusesWith(http.StatusTooManyRequests, "too_many_requests"),
	)
}
