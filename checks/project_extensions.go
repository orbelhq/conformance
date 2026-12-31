package checks

import (
	"context"
	"errors"
	"net/http"

	"github.com/orbelhq/conformance/api"
)

const (
	// badgeProfile and badgeAdminGreetings accept the callers that the project recognizes by itself, with their badge.
	badgeProfile        = "/v1/badge-profiles/current"
	badgeAdminGreetings = "/v1/badge-admin-greetings"
)

// projectExtensions are the contracts of the core that a project keeps with its own classes.
func projectExtensions() []Check {
	return []Check{
		{Says: "opens to the callers that the project recognizes only the routes that name them",
			Rules: []string{"K11"}, Step: 11, Run: onAPIKeyServer(nil, opensRoutesThatAcceptBadges)},
		{Says: "gives the callers that the project recognizes, and the sessions, no more rights than those of the user",
			Rules: []string{"K11"}, Step: 11, Run: onAPIKeyServer(nil, addsNoRightWithBadges)},
		{Says: "refuses to start when a class of the project receives an inner class of the core",
			Rules: []string{"K11"}, Step: 11,
			Run: refusesFaultyWitness("inner-class", startRefusal{says: []string{"DoorKeeper"}})},
	}
}

func opensRoutesThatAcceptBadges(ctx context.Context, server apiKeyServer) error {
	seller, key, err := server.createSellerWithKey(ctx)
	if err != nil {
		return err
	}

	failures := []error{
		seller.opensProfileAt(ctx, badgeProfile, "Badge "+seller.id),
		seller.opensProfileAt(ctx, badgeProfile, "Bearer "+seller.token),
		isCallerNotAccepted(seller.sendWith(ctx, key.Key, http.MethodGet, badgeProfile)),
		isUnauthenticated(seller.sendWithAuthorization(ctx, "Badge unknown", http.MethodGet, badgeProfile)),
	}

	for _, one := range []api.Request{
		{Method: http.MethodGet, Path: profile},
		{Method: http.MethodGet, Path: privateProfile},
		{Method: http.MethodGet, Path: sessions},
		{Method: http.MethodDelete, Path: currentSession},
		{Method: http.MethodGet, Path: keys},
		{Method: http.MethodPost, Path: keys, Body: "{" + field("name", keyName) + "}"},
		{Method: http.MethodDelete, Path: keys + "/" + key.ID},
		{Method: http.MethodPost, Path: revokeAllKeys},
	} {
		one.Headers = map[string]string{"Authorization": "Badge " + seller.id}
		answer := seller.client.Send(ctx, one)
		failures = append(failures, isBadgeRefused(answer))
	}

	return errors.Join(append(failures, seller.opensProfileWith(ctx, key.Key), seller.isSignedIn(ctx))...)
}

// isBadgeRefused accepts a refusal of either kind: the rules name the one of the keys of the core only.
func isBadgeRefused(answer api.Answer) error {
	if answer.Status == http.StatusUnauthorized {
		return isUnauthenticated(answer)
	}

	if isForbidden(answer) == nil {
		return nil
	}

	return isCallerNotAccepted(answer)
}

func addsNoRightWithBadges(ctx context.Context, server apiKeyServer) error {
	owner, err := server.createKeyOwner(ctx, sellerRole)
	if err != nil {
		return err
	}

	greet := func(authorization string) api.Answer {
		return owner.sendWithAuthorization(ctx, authorization, http.MethodPost, badgeAdminGreetings)
	}
	badge, session := "Badge "+owner.id, "Bearer "+owner.token

	return errors.Join(
		isForbidden(greet(badge)),
		isForbidden(greet(session)),
		owner.changeRole(ctx, adminRole),
		greet(badge).Is(http.StatusNoContent),
		greet(session).Is(http.StatusNoContent),
	)
}

func (o keyOwner) sendWithAuthorization(ctx context.Context, authorization, method, path string) api.Answer {
	return o.client.Send(ctx, api.Request{
		Method: method, Path: path, Headers: map[string]string{"Authorization": authorization},
	})
}

// opensProfileAt checks that an address gives the profile of this user.
func (o keyOwner) opensProfileAt(ctx context.Context, path, authorization string) error {
	var shown struct {
		ID string `json:"id"`
	}

	answer := o.sendWithAuthorization(ctx, authorization, http.MethodGet, path)

	err := answer.Read(http.StatusOK, &shown)
	if err == nil && shown.ID != o.id {
		err = answer.Wrong("the caller is not the user %q", o.id)
	}

	return err
}
