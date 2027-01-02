package checks

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

func callersWithAPIKeys() []Check {
	return []Check{
		{Says: "opens with an API key the routes that accept it, in the name of its user",
			Rules: []string{"J7", "J8"}, Step: 10, Run: onAPIKeyServer(nil, opensRoutesThatAcceptKeys)},
		{Says: "refuses an API key on every other route, those of the sessions and of the keys included",
			Rules: []string{"J7", "J11"}, Step: 10, Run: onAPIKeyServer(nil, refusesKeysElsewhere)},
		{Says: "ignores an API key on a public route",
			Rules: []string{"J11"}, Step: 10, Run: onAPIKeyServer(nil, ignoresKeysOnPublicRoutes)},
		{Says: "refuses a text that is almost an API key, and a key that comes in another place",
			Rules: []string{"J7", "H25"}, Step: 10, Run: onAPIKeyServer(nil, refusesWhatIsNotAKey)},
		{Says: "gives an API key the rights that its user has now",
			Rules: []string{"J8"}, Step: 10, Run: onAPIKeyServer(nil, followsTheRightsOfTheUser)},
		{Says: "keeps the API keys of a user when all its sessions end",
			Rules: []string{"J8", "J10"}, Step: 10, Run: onAPIKeyServer(nil, keepsKeysWithoutSessions)},
		{Says: "counts REQUESTS_PER_MINUTE for each API key",
			Rules: []string{"J11", "H18"}, Step: 10,
			Run: onAPIKeyServer(program.Settings{"REQUESTS_PER_MINUTE": "3"}, countsEachKey)},
		{Says: "has no address for the API keys when no route accepts one",
			Rules: []string{"J7"}, Step: 10, Run: onAccountServer(nil, withMember(hasNoAPIKeyAddresses))},
		{Says: "refuses to start without API_KEY_PREFIX when a route accepts an API key",
			Rules: []string{"J9", "P2"}, Step: 10, Run: onAPIKeyWitness(startRefusal{
				program.Settings{"ENCRYPTION_KEY": encryptionKey("k")}, []string{"API_KEY_PREFIX"},
			}.check)},
		{Says: "refuses to start with a wrong API_KEY_PREFIX",
			Rules: []string{"J9", "L9"}, Step: 10, Run: onAPIKeyWitness(refusesWrongPrefixes)},
		{Says: "refuses to start without the table of the API keys, and gives the command that writes it",
			Rules: []string{"J9", "K18"}, Step: 10, Run: onAPIKeyWitness(refusesWithoutMigrationOf(
				"api_keys", startRefusal{apiKeySettings(), []string{"orbel add api-keys"}},
			))},
	}
}

func refusesWrongPrefixes(ctx context.Context, witness Witness) error {
	return checkEach(map[string]string{
		"one letter": "a", "21 letters": strings.Repeat("a", 21), "the secret of another setting": misplacedValue,
		"a capital":      "Acme",
		"a digit first":  "1acme",
		"a line":         "acme_shop",
		"another letter": "acmé",
	}, func(prefix string) error {
		settings := apiKeySettings()
		settings["API_KEY_PREFIX"] = prefix

		return startRefusal{settings, []string{"API_KEY_PREFIX"}}.check(ctx, witness)
	})
}

func opensRoutesThatAcceptKeys(ctx context.Context, server apiKeyServer) error {
	seller, key, err := server.createSellerWithKey(ctx)
	if err != nil {
		return err
	}

	other, otherKey, err := server.createSellerWithKey(ctx)

	return errors.Join(
		err,
		seller.opensProfileWith(ctx, key.Key),
		other.opensProfileWith(ctx, otherKey.Key),
		seller.opensProfileWith(ctx, seller.token),
		seller.send(ctx, http.MethodGet, privateProfile, "").Is(http.StatusOK),
	)
}

func refusesKeysElsewhere(ctx context.Context, server apiKeyServer) error {
	seller, key, err := server.createSellerWithKey(ctx)
	if err != nil {
		return err
	}

	caller := keyOwner{user{client: seller.client, token: key.Key}, seller.id}
	return errors.Join(
		isCallerNotAccepted(caller.send(ctx, http.MethodGet, privateProfile, "")),
		isCallerNotAccepted(caller.send(ctx, http.MethodGet, sessions, "")),
		isCallerNotAccepted(caller.send(ctx, http.MethodDelete, currentSession, "")),
		isCallerNotAccepted(caller.send(ctx, http.MethodDelete, sessions+"/"+key.ID, "")),
		isCallerNotAccepted(caller.requestKey(ctx, keyName)),
		isCallerNotAccepted(caller.send(ctx, http.MethodGet, keys, "")),
		isCallerNotAccepted(caller.send(ctx, http.MethodDelete, keys+"/"+key.ID, "")),
		isCallerNotAccepted(caller.send(ctx, http.MethodPost, revokeAllKeys, "")),
		seller.opensProfileWith(ctx, key.Key),
		seller.isSignedIn(ctx),
	)
}

// ignoresKeysOnPublicRoutes sends a right key, then the same one once it is over.
func ignoresKeysOnPublicRoutes(ctx context.Context, server apiKeyServer) error {
	seller, key, err := server.createSellerWithKey(ctx)
	if err != nil {
		return err
	}

	other, err := server.createKeyOwner(ctx, sellerRole)

	return errors.Join(
		err,
		other.signsInWhileItSends(ctx, key.Key),
		seller.send(ctx, http.MethodDelete, keys+"/"+key.ID, "").Is(http.StatusNoContent),
		other.signsInWhileItSends(ctx, key.Key),
	)
}

// signsInWhileItSends the key of somebody else: the session is the one of the sign in.
func (o keyOwner) signsInWhileItSends(ctx context.Context, key string) error {
	sender := user{client: o.client, token: key}

	signedIn, err := o.withTokenOf(sender.send(ctx, http.MethodPost, sessions, "{"+field("userId", o.id)+"}"))

	return errors.Join(err, o.opensProfileWith(ctx, signedIn.token))
}

func refusesWhatIsNotAKey(ctx context.Context, server apiKeyServer) error {
	seller, key, err := server.createSellerWithKey(ctx)
	if err != nil {
		return err
	}

	hash := sha256.Sum256([]byte(key.Key))
	last := len(key.Key) - 1

	headers := map[string]map[string]string{
		"another last character":  {"Authorization": "Bearer " + key.Key[:last] + otherCharacter(key.Key[last])},
		"another first character": {"Authorization": "Bearer acme_" + otherCharacter(key.Key[5]) + key.Key[6:]},
		"another prefix":          {"Authorization": "Bearer other_" + key.Key[5:]},
		"no prefix":               {"Authorization": "Bearer " + key.Key[5:]},
		"one more character":      {"Authorization": "Bearer " + key.Key + "0"},
		"its identifier":          {"Authorization": "Bearer " + key.ID},
		"its hash":                {"Authorization": "Bearer " + hex.EncodeToString(hash[:])},
		"no scheme":               {"Authorization": key.Key},
		"another scheme":          {"Authorization": "Basic " + base64.StdEncoding.EncodeToString([]byte(key.Key+":"))},
		"another header":          {"X-Api-Key": key.Key},
		"a cookie":                {"Cookie": "api_key=" + key.Key},
	}

	return errors.Join(
		checkEach(headers, func(sent map[string]string) error {
			return isUnauthenticated(seller.client.Send(ctx, api.Request{Method: http.MethodGet, Path: profile, Headers: sent}))
		}),
		isUnauthenticated(seller.client.Get(ctx, profile+"?api_key="+key.Key)),
		seller.opensProfileWith(ctx, key.Key),
	)
}

func isUnauthenticated(answer api.Answer) error {
	return answer.RefusesWith(http.StatusUnauthorized, "unauthenticated")
}

func isCallerNotAccepted(answer api.Answer) error {
	return answer.RefusesWith(http.StatusForbidden, "caller_not_accepted")
}

func followsTheRightsOfTheUser(ctx context.Context, server apiKeyServer) error {
	owner, err := server.createKeyOwner(ctx, adminRole)
	if err != nil {
		return err
	}

	key, err := owner.createKey(ctx, keyName)
	greet := func() api.Answer { return owner.sendWith(ctx, key.Key, http.MethodPost, adminGreetings) }

	return errors.Join(
		err,
		greet().Is(http.StatusNoContent),
		owner.changeRole(ctx, sellerRole),
		isForbidden(greet()),
		owner.opensProfileWith(ctx, key.Key),
		owner.changeRole(ctx, adminRole),
		greet().Is(http.StatusNoContent),
	)
}

func keepsKeysWithoutSessions(ctx context.Context, server apiKeyServer) error {
	seller, key, err := server.createSellerWithKey(ctx)
	if err != nil {
		return err
	}

	return errors.Join(seller.endSessions(ctx), seller.opensProfileWith(ctx, key.Key))
}

// countsEachKey creates two keys with the session, which can then send one more request.
func countsEachKey(ctx context.Context, server apiKeyServer) error {
	seller, key, err := server.createSellerWithKey(ctx)
	if err != nil {
		return err
	}

	other, err := seller.createKey(ctx, keyName)
	if err != nil {
		return err
	}

	answers := atOnce(9, func() api.Answer { return seller.sendWith(ctx, key.Key, http.MethodGet, profile) })

	return errors.Join(
		acceptsPerMinute(answers, 3),
		seller.opensProfileWith(ctx, other.Key),
		seller.opensProfileWith(ctx, seller.token),
	)
}

// acceptsPerMinute reads the answers of more requests than a caller has. The minute of the core can end between them:
// the caller then has a part of a second one.
func acceptsPerMinute(answers []api.Answer, limit int) error {
	accepted, err := countOf(answers, http.StatusOK, http.StatusTooManyRequests)
	if err == nil && (accepted < limit || accepted > 2*limit) {
		err = fmt.Errorf("%d requests of a key were accepted, expected %d", accepted, limit)
	}

	return errors.Join(err, checkEachWithStatus(answers, http.StatusTooManyRequests, isRateLimited))
}

func hasNoAPIKeyAddresses(ctx context.Context, _ accountServer, member user) error {
	body := "{" + field("name", "Till") + "}"

	return errors.Join(
		member.send(ctx, http.MethodPost, keys, body).RefusesWith(http.StatusNotFound, "route_not_found"),
		member.send(ctx, http.MethodGet, keys, "").RefusesWith(http.StatusNotFound, "route_not_found"),
		member.send(ctx, http.MethodDelete, keys, "").RefusesWith(http.StatusNotFound, "route_not_found"),
		member.send(ctx, http.MethodDelete, keys+"/01a2bebf-bad9-7eff-9eb7-f547342e8c61", "").
			RefusesWith(http.StatusNotFound, "route_not_found"),
	)
}
