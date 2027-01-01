package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/mcp"
	"github.com/orbelhq/conformance/program"
)

func toolCallers() []Check {
	return []Check{
		{Says: "lets an AI act with a session, an API key or what the project recognizes, as the user who owns it",
			Rules: []string{"U6"}, Step: 15, Run: onToolServer(nil, actsForTheirUser)},
		{Says: "does not open the address of the tools to a signed request",
			Rules: []string{"U6", "J57"}, Step: 15, Run: onToolServer(nil, refusesSignedMessages)},
	}
}

func actsForTheirUser(ctx context.Context, server toolServer) error {
	seller, key, err := server.createSellerWithKey(ctx)
	if err != nil {
		return err
	}

	err = checkEach(map[string]string{
		"session": "Bearer " + seller.token, "key": "Bearer " + key.Key, "badge": "Badge " + seller.id,
	}, func(authorization string) error {
		_, useErr := seller.application().withAuthorization(authorization).
			uses(ctx, placeOrder, map[string]any{"product": "tea"})

		return useErr
	})

	placed, readErr := seller.orders(ctx)

	return errors.Join(err, readErr, hasOrders(placed, 3))
}

func hasOrders(placed []storedOrder, count int) error {
	if len(placed) != count {
		return fmt.Errorf("the user has %d orders, expected %d", len(placed), count)
	}

	return nil
}

func refusesSignedMessages(ctx context.Context, server toolServer) error {
	partner, err := server.createPartner(ctx)
	if err != nil {
		return err
	}

	opened := partner.readsTransfers(ctx)

	return errors.Join(opened, checkEach(map[string]mcp.Message{
		"the list": mcp.ListOf(mcp.July2026), "the tool of a route that accepts it": mcp.CallOf(listTransfers, nil),
	}, func(message mcp.Message) error {
		request, err := message.Request()
		if err != nil {
			return err
		}

		answer := partner.sendSigned(ctx, request)
		if answer.Failure() == nil && answer.Status != http.StatusUnauthorized && answer.Status != http.StatusForbidden {
			return answer.Wrong("the status is %d, expected 401 or 403", answer.Status)
		}

		return answer.Failure()
	}))
}

func toolWebsites() []Check {
	return []Check{
		{Says: "answers to an AI from a website only when ALLOWED_ORIGINS names it",
			Rules: []string{"U8"}, Step: 15, Run: answersOnlyToItsWebsites},
	}
}

func answersOnlyToItsWebsites(ctx context.Context, witness Witness) error {
	const evilSite = "https://evil.example"

	return errors.Join(
		onToolServer(nil, withToolUser(func(ctx context.Context, owner keyOwner, seller application) error {
			return refusesTheWebsite(ctx, owner, seller, ourSite)
		}))(ctx, witness),
		onToolServer(program.Settings{"ALLOWED_ORIGINS": ourSite},
			withToolUser(func(ctx context.Context, owner keyOwner, seller application) error {
				return errors.Join(
					refusesTheWebsite(ctx, owner, seller, evilSite), refusesTheWebsite(ctx, owner, seller, "null"),
					seller.worksFromTheWebsite(ctx, ourSite),
				)
			}))(ctx, witness),
	)
}

func (a application) from(site string) application {
	return a.withHeader("Origin", site)
}

// refusesTheWebsite tries to order too: a refusal that comes after the work is too late.
func refusesTheWebsite(ctx context.Context, owner keyOwner, seller application, site string) error {
	refused := func(answer api.Answer) error {
		return answer.RefusesWith(http.StatusForbidden, "origin_not_allowed")
	}

	err := errors.Join(
		refused(seller.from(site).send(ctx, mcp.ListOf(mcp.July2026))),
		refused(seller.from(site).call(ctx, placeOrder, map[string]any{"product": "tea"})),
		refused(application{client: seller.client}.from(site).send(ctx, mcp.ListOf(mcp.July2026))),
	)

	placed, readErr := owner.orders(ctx)

	return errors.Join(err, readErr, hasOrders(placed, 0))
}

// worksFromTheWebsite asks first what a browser asks, with the headers that the protocol needs.
func (a application) worksFromTheWebsite(ctx context.Context, site string) error {
	needed := []string{"Authorization", "Content-Type", mcp.VersionHeader, mcp.MethodHeader, mcp.NameHeader}

	question := a.client.Send(ctx, api.Request{Method: http.MethodOptions, Path: mcp.Path, Headers: map[string]string{
		"Origin": site, "Access-Control-Request-Method": http.MethodPost,
		"Access-Control-Request-Headers": strings.Join(sortedInLowercase(needed), ","),
	}})

	answer := a.from(site).call(ctx, listOrders, nil)
	result, err := toolResultOf(answer)
	if err == nil && result.IsError {
		err = answer.Wrong("the tool is refused")
	}

	failures := []error{err, letsTheSiteCall(question, http.MethodPost), headerContains(answer, allowedHeader, site)}

	for _, name := range needed {
		failures = append(failures, headerContains(question, "Access-Control-Allow-Headers", name))
	}

	return errors.Join(failures...)
}
