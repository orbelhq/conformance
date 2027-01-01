package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/databases"
)

// lastSignInMethods checks who removes a linked account, and what must remain to sign in.
func (s *sharedProviders) lastSignInMethods() []Check {
	return slices.Concat(
		[]Check{
			{Says: "removes a linked account for its owner, and for nobody else",
				Rules: []string{"J51"}, Step: 11, Run: s.onServer(removesALink)},
			{Says: "removes a linked account less than 10 minutes after the sign in, and not later",
				Rules: []string{"J30", "J51"}, Step: 11, Run: s.onServerWithOlderSessions(asksForARecentSignInToUnlink)},
			{Says: "keeps the last account of Google or Apple of a user who has no other way to sign in",
				Rules: []string{"J51"}, Step: 11, Run: s.onServer(keepsTheLastLink)},
			{Says: "removes the last linked account of a user who has a password",
				Rules: []string{"J51"}, Step: 11, Run: onWitnessIn("auth/google-for-known-users",
					onSQLiteProject(s.withServer(countsThePassword)))},
			{Says: "counts a phone as a way to sign in, and neither a passkey, a PIN, nor an email that gets no code",
				Rules: []string{"J51"}, Step: 11, Run: s.onDeviceServer(countsThePhoneOnly)},
		},
		s.onEachDatabase(
			Check{Says: "keeps one linked account when the two last ones are removed together",
				Rules: []string{"J51"}, Step: 11},
			keepsOneLinkOfEachPair,
		),
	)
}

func (u user) removeLink(ctx context.Context, id string) api.Answer {
	return u.send(ctx, http.MethodDelete, accountLinks+"/"+id, "")
}

// removeLinkTo removes the only account of this provider.
func (u user) removeLinkTo(ctx context.Context, provider string) api.Answer {
	links, err := listOf[linkView](ctx, u, accountLinks)
	if err != nil {
		return api.Failed(err)
	}

	at := slices.IndexFunc(links, func(one linkView) bool { return one.Provider == provider })
	if at < 0 {
		return api.Failed(errors.New("the user has no link to " + provider))
	}

	return u.removeLink(ctx, links[at].ID)
}

func isLastSignInMethod(answer api.Answer) error {
	return answer.RefusesWith(http.StatusConflict, "last_sign_in_method")
}

func removesALink(ctx context.Context, server serverWithProviders) error {
	google := server.onGoogle("ada")

	member, err := server.member().openSession(ctx)
	teammate, teammateErr := server.addTeammate(ctx)

	var added linkView

	if err = errors.Join(
		err, teammateErr, server.link(ctx, member, google).Read(http.StatusCreated, &added),
		server.link(ctx, member, server.onApple("ada")).Is(http.StatusCreated),
	); err != nil {
		return err
	}

	nobody := user{client: server.client, token: "not-a-token"}
	err = errors.Join(
		nobody.removeLink(ctx, added.ID).RefusesWith(http.StatusUnauthorized, "unauthenticated"),
		teammate.removeLink(ctx, added.ID).Refuses(http.StatusNotFound), member.hasLinks(ctx, "apple", "google"),
		member.removeLink(ctx, added.ID).Is(http.StatusNoContent), member.hasLinks(ctx, "apple"),
		member.removeLink(ctx, added.ID).Refuses(http.StatusNotFound), member.isSignedIn(ctx),
	)
	newcomer, newcomerErr := server.openSessionAs(ctx, google)

	return errors.Join(err, newcomerErr, newcomer.hasSessions(ctx, 1), member.hasSessions(ctx, 1))
}

func asksForARecentSignInToUnlink(ctx context.Context, server serverWithProviders, database *databases.Database) error {
	member, err := server.member().openSession(ctx)

	return errors.Join(
		err, server.link(ctx, member, server.onGoogle("ada")).Is(http.StatusCreated),
		server.link(ctx, member, server.onApple("ada")).Is(http.StatusCreated),
		server.age(ctx, database, sessionStarts, 9), member.removeLinkTo(ctx, "google").Is(http.StatusNoContent),
		server.age(ctx, database, sessionStarts, 1), needsARecentSignIn(member.removeLinkTo(ctx, "apple")),
		member.hasLinks(ctx, "apple"),
	)
}

// keepsTheLastLink has a user without an email, then one whose email receives codes.
func keepsTheLastLink(ctx context.Context, server serverWithProviders) error {
	google := server.onGoogle("ada")

	created, err := server.openSessionAs(ctx, google)
	reachable, reachableErr := server.openSessionAs(ctx, server.onGoogle("grace").withEmail(gmail))

	return errors.Join(
		err, reachableErr,
		isLastSignInMethod(created.removeLinkTo(ctx, "google")), server.signInAs(ctx, google).Is(http.StatusCreated),
		server.link(ctx, created, server.onApple("ada")).Is(http.StatusCreated),
		created.removeLinkTo(ctx, "google").Is(http.StatusNoContent),
		isLastSignInMethod(created.removeLinkTo(ctx, "apple")), created.hasLinks(ctx, "apple"),
		reachable.removeLinkTo(ctx, "google").Is(http.StatusNoContent), reachable.hasLinks(ctx),
	)
}

func countsThePassword(ctx context.Context, server serverWithProviders) error {
	member, err := server.member().openSession(ctx)

	return errors.Join(
		err, server.link(ctx, member, server.onGoogle("ada")).Is(http.StatusCreated),
		member.removeLinkTo(ctx, "google").Is(http.StatusNoContent), member.hasLinks(ctx),
		server.member().signIn(ctx).Is(http.StatusCreated),
	)
}

func countsThePhoneOnly(ctx context.Context, server deviceServer) error {
	google := server.onGoogle("ada").withEmail(gmail)
	created, err := server.openSessionAs(ctx, google)
	_, passkeyErr := created.addPasskey(ctx)

	if err = errors.Join(
		err, passkeyErr, created.choosePIN(ctx, memberPIN).Is(http.StatusCreated),
		isLastSignInMethod(created.removeLinkTo(ctx, "google")),
	); err != nil {
		return err
	}

	passkey, err := created.onlyPasskey(ctx)
	if err = errors.Join(
		err, created.removePasskey(ctx, passkey.ID).Is(http.StatusNoContent), server.addPhone(ctx, created),
	); err != nil {
		return err
	}

	again, err := server.openSessionAs(ctx, google)

	return errors.Join(err, again.removeLinkTo(ctx, "google").Is(http.StatusNoContent), again.hasLinks(ctx))
}

func keepsOneLinkOfEachPair(ctx context.Context, server serverWithProviders) error {
	const times = 8

	var failures []error

	for number := range times {
		failures = append(failures, server.keepsOneLinkOfTwo(ctx, fmt.Sprint("person ", number)))
	}

	return errors.Join(failures...)
}

func (s serverWithProviders) keepsOneLinkOfTwo(ctx context.Context, subject string) error {
	created, err := s.openSessionAs(ctx, s.onGoogle(subject))
	if err = errors.Join(err, s.link(ctx, created, s.onApple(subject)).Is(http.StatusCreated)); err != nil {
		return err
	}

	links, err := listOf[linkView](ctx, created, accountLinks)
	if err != nil {
		return err
	}

	both := make(chan string, len(links))
	for _, one := range links {
		both <- one.ID
	}

	answers := atOnce(len(links), func() api.Answer { return created.removeLink(ctx, <-both) })
	removed, err := countOf(answers, http.StatusNoContent, http.StatusConflict, http.StatusServiceUnavailable)
	remaining, listErr := listOf[linkView](ctx, created, accountLinks)

	if err = errors.Join(err, listErr); err == nil && len(remaining) != len(links)-min(removed, 1) {
		err = errors.New("two removals together left no way to sign in, or kept a link that was removed")
	}

	return errors.Join(err, checkEachWithStatus(answers, http.StatusConflict, isLastSignInMethod))
}
