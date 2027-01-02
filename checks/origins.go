package checks

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

const (
	allowedHeader = "Access-Control-Allow-Origin"
	ourSite       = "https://shop.example.com"
)

func origins() []Check {
	return []Check{
		{Says: "lets no website call it without a setting", Rules: []string{"P15"}, Step: 6, Run: allowsNoSite},
		{Says: "lets the websites of ALLOWED_ORIGINS call it, with a fixed list of headers, and no other one",
			Rules: []string{"P15"}, Step: 6,
			Run: onServer(program.Settings{"ALLOWED_ORIGINS": "https://team.example.com," + ourSite}, allowsItsSites)},
		{Says: "lets a website send the header of a route, and read the ones that a middleware adds",
			Rules: []string{"P15"}, Step: 6,
			Run: onCheckpointServer(program.Settings{"ALLOWED_ORIGINS": ourSite}, allowsTheHeadersOfTheProject)},
		{Says: "refuses to start with a website that is not well written",
			Rules: []string{"P15", "L9", "P2"}, Step: 6, Run: refusesAWrongSite},
	}
}

func from(site, method string) api.Request {
	return api.Request{Method: method, Path: countries + "FR", Headers: map[string]string{"Origin": site}}
}

func allowsNoSite(ctx context.Context, witness Witness) error {
	return isNotAllowed(ctx, witness.API(), ourSite)
}

func isNotAllowed(ctx context.Context, client api.Client, site string) error {
	question := from(site, http.MethodOptions)
	question.Headers["Access-Control-Request-Method"] = http.MethodGet

	// The core answers: only the browser keeps the answer from the other website.
	read := client.Send(ctx, from(site, http.MethodGet))
	failures := []error{read.Is(http.StatusOK)}

	for _, answer := range []api.Answer{read, client.Send(ctx, question)} {
		failures = append(failures, answer.Failure())

		if allowed := answer.Headers.Get(allowedHeader); allowed != "" {
			failures = append(failures, answer.Wrong("%s is %q for %s, expected nothing", allowedHeader, allowed, site))
		}
	}

	return errors.Join(failures...)
}

func allowsItsSites(ctx context.Context, server *program.Server) error {
	client := api.Client{Address: server.Address}

	answer := client.Send(ctx, from(ourSite, http.MethodGet))
	failures := []error{
		answer.Is(http.StatusOK),
		headerContains(answer, allowedHeader, ourSite),
		headerContains(answer, "Vary", "Origin"),
	}

	question := from(ourSite, http.MethodOptions)
	question.Headers["Access-Control-Request-Method"] = http.MethodGet
	question.Headers["Access-Control-Request-Headers"] = strings.Join(sortedInLowercase(allowedRequestHeaders()), ",")
	before := client.Send(ctx, question)

	failures = append(
		failures,
		letsTheSiteCall(before, http.MethodGet),
		listsExactly(before, "Access-Control-Allow-Headers", allowedRequestHeaders()),
		listsExactly(answer, "Access-Control-Expose-Headers", exposedHeaders()),
		before.CheckHeader("Access-Control-Max-Age", "600"),
		allowsNoOtherHeader(ctx, client),
	)

	for _, site := range []string{
		"https://shop.example.com.evil.test", "http://shop.example.com", "https://evil-shop.example.com", "null",
	} {
		failures = append(failures, isNotAllowed(ctx, client, site))
	}

	return errors.Join(failures...)
}

func allowsTheHeadersOfTheProject(ctx context.Context, server checkpointServer) error {
	question := from(ourSite, http.MethodOptions)
	question.Path = checkpointsWithHeaders
	question.Headers["Access-Control-Request-Method"] = http.MethodPost
	question.Headers["Access-Control-Request-Headers"] = "x-door"

	call := from(ourSite, http.MethodPost)
	call.Path, call.Body = checkpointsWithHeaders, done
	call.Headers["X-Door"] = "north"
	maps.Copy(call.Headers, server.user.authorization())

	before, answer := server.user.client.Send(ctx, question), server.user.client.Send(ctx, call)

	return errors.Join(
		letsTheSiteCall(before, http.MethodPost),
		listsExactly(before, "Access-Control-Allow-Headers", append(allowedRequestHeaders(), "X-Door")),
		answer.Is(http.StatusNoContent),
		headerContains(answer, allowedHeader, ourSite),
		listsExactly(answer, "Access-Control-Expose-Headers",
			append(exposedHeaders(), "X-Added", outerHeader, "X-InnerMiddleware")),
	)
}

// letsTheSiteCall reads the answer to the question that a browser asks before it calls.
func letsTheSiteCall(before api.Answer, method string) error {
	if before.Failure() == nil && before.Status >= http.StatusMultipleChoices {
		return before.Wrong("the browser asks before it calls, and the status is %d", before.Status)
	}

	return errors.Join(
		before.Failure(),
		headerContains(before, allowedHeader, ourSite),
		headerContains(before, "Access-Control-Allow-Methods", method),
	)
}

// allowedRequestHeaders are those that a website may send.
func allowedRequestHeaders() []string {
	return []string{
		"Authorization", "Content-Type", "Idempotency-Key", "If-Match", "If-None-Match", "X-Request-Id", "traceparent",
	}
}

// exposedHeaders are those that a website may read.
func exposedHeaders() []string {
	return []string{
		"ETag", "Location", "Retry-After", "RateLimit", "RateLimit-Policy", "X-Request-Id", "Content-Disposition",
		"Deprecation", "Sunset", "Link",
	}
}

// listsExactly compares two lists of names of headers, in any order and with any capitals.
func listsExactly(answer api.Answer, name string, expected []string) error {
	written := strings.Join(answer.Headers.Values(name), ",")
	listed := sortedInLowercase(strings.Split(strings.ReplaceAll(written, " ", ""), ","))
	wanted := sortedInLowercase(expected)

	if !slices.Equal(listed, wanted) {
		return answer.Wrong("%s lists %q, expected %q", name, listed, wanted)
	}

	return nil
}

// sortedInLowercase writes names of headers as a browser does.
func sortedInLowercase(names []string) []string {
	return slices.Sorted(strings.SplitSeq(strings.ToLower(strings.Join(names, ",")), ","))
}

// allowsNoOtherHeader accepts any answer that does not allow the header, except a failure of the server.
func allowsNoOtherHeader(ctx context.Context, client api.Client) error {
	question := from(ourSite, http.MethodOptions)
	question.Headers["Access-Control-Request-Method"] = http.MethodGet
	question.Headers["Access-Control-Request-Headers"] = "x-other"

	answer := client.Send(ctx, question)

	allowed := strings.ToLower(strings.Join(answer.Headers.Values("Access-Control-Allow-Headers"), ","))
	if strings.Contains(allowed, "x-other") || strings.Contains(allowed, "*") {
		return answer.Wrong("a website may send the header X-Other")
	}

	if answer.Status >= http.StatusInternalServerError {
		return answer.Wrong("the status is %d", answer.Status)
	}

	return answer.Failure()
}

func headerContains(answer api.Answer, name, expected string) error {
	if written := answer.Headers.Get(name); !strings.Contains(strings.ToLower(written), strings.ToLower(expected)) {
		return answer.Wrong("%s is %q, expected %q in it", name, written, expected)
	}

	return nil
}

func refusesAWrongSite(ctx context.Context, witness Witness) error {
	return checkEach(
		map[string]string{
			"no address": misplacedValue, "no https": "shop.example.com", "a page": ourSite + "/cart", "everybody": "*",
		},
		func(site string) error {
			return startRefusal{program.Settings{"ALLOWED_ORIGINS": site}, []string{"ALLOWED_ORIGINS"}}.check(ctx, witness)
		},
	)
}
