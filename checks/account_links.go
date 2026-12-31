package checks

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/openid"
	"github.com/orbelhq/conformance/program"
)

// accountLinks checks how a signed in user adds an account of Google or Apple.
func (s *sharedProviders) accountLinks() []Check {
	return slices.Concat(
		[]Check{
			{Says: "links an account of Google and one of Apple to the account that is open, and both sign in to it",
				Rules: []string{"J50"}, Step: 11, Run: s.onServer(linksBothProviders)},
			{Says: "gives an account of Google or Apple that already opens an account to nobody else",
				Rules: []string{"J50"}, Step: 11, Run: s.onServer(givesALinkToOneAccount)},
			{Says: "links and shows an account of Google or Apple for nobody who is not signed in",
				Rules: []string{"J50"}, Step: 11, Run: s.onServer(linksNothingForAStranger)},
			{Says: "links an account of Google or Apple less than 10 minutes after the sign in, and not later",
				Rules: []string{"J30"}, Step: 11, Run: s.onServerWithOlderSessions(asksForARecentSignInToLink)},
			{Says: "removes the linked accounts when the user changes or resets the password",
				Rules: []string{"J32"}, Step: 11, Run: s.onServer(whileCodesLeave(removesLinksWithThePassword))},
			{Says: "opens no account, and creates none, for an account of Google that nobody linked",
				Rules: []string{"J50"}, Step: 11, Run: onWitnessIn("auth/google-for-known-users",
					onSQLiteProject(s.withServer(refusesUnlinkedAccounts)))},
		},
		s.onEachDatabase(
			Check{Says: "links an account of Google to one account when two users ask for it together",
				Rules: []string{"J50"}, Step: 11},
			linksToOneAccountAtOnce,
		),
	)
}

func linksBothProviders(ctx context.Context, server serverWithProviders) error {
	member, err := server.member().openSession(ctx)
	if err != nil {
		return err
	}

	google, apple := server.onGoogle("ada"), server.onApple("ada")

	var added linkView

	err = server.link(ctx, member, google).Read(http.StatusCreated, &added)
	if err == nil && (added.ID == "" || added.Provider != "google" || !isAboutNow(added.CreatedAt)) {
		err = fmt.Errorf("a new link to Google is %+v", added)
	}

	return errors.Join(
		err, member.hasLinks(ctx, "google"), server.link(ctx, member, apple).Is(http.StatusCreated),
		member.hasLinks(ctx, "apple", "google"),
		server.signInAs(ctx, google).Is(http.StatusCreated), server.signInAs(ctx, apple).Is(http.StatusCreated),
		member.hasSessions(ctx, 3),
	)
}

func isLinkedAlready(answer api.Answer) error {
	return answer.RefusesWith(http.StatusConflict, "account_already_linked")
}

func givesALinkToOneAccount(ctx context.Context, server serverWithProviders) error {
	linked, newcomer := server.onGoogle("linked"), server.onApple("newcomer")
	member, err := server.member().openSession(ctx)
	teammate, teammateErr := server.addTeammate(ctx)
	created, createdErr := server.openSessionAs(ctx, newcomer)

	if err = errors.Join(err, teammateErr, createdErr); err != nil {
		return err
	}

	return errors.Join(
		server.link(ctx, member, linked).Is(http.StatusCreated),
		isLinkedAlready(server.link(ctx, teammate, linked)), isLinkedAlready(server.link(ctx, teammate, newcomer)),
		teammate.hasLinks(ctx), member.hasLinks(ctx, "google"), created.hasLinks(ctx, "apple"),
		server.signInAs(ctx, linked).Is(http.StatusCreated), member.hasSessions(ctx, 2), teammate.hasSessions(ctx, 1),
	)
}

func linksNothingForAStranger(ctx context.Context, server serverWithProviders) error {
	nobody := user{client: server.client, token: "not-a-token"}

	return checkEach(map[string]api.Answer{
		"the addition": server.link(ctx, nobody, server.onGoogle("ada")),
		"the list":     nobody.send(ctx, http.MethodGet, accountLinks, ""),
	}, func(answer api.Answer) error {
		return answer.RefusesWith(http.StatusUnauthorized, "unauthenticated")
	})
}

// onServerWithOlderSessions gives a check its own server, whose sessions can be made older.
func (s *sharedProviders) onServerWithOlderSessions(
	run func(context.Context, serverWithProviders, *databases.Database) error,
) func(context.Context, Witness) error {
	return onProviderWitness(onPostgreSQLProject(func(
		ctx context.Context, own project, database *databases.Database,
	) error {
		team, teamErr := openid.NewAppleTeam()
		settings, err := providerSettings(team)
		maps.Copy(own.settings, settings)

		if err = errors.Join(teamErr, err, own.migrateWithOldSessionStore(ctx, database)); err != nil {
			return err
		}

		return s.withServer(func(ctx context.Context, server serverWithProviders) error {
			return run(ctx, server, database)
		})(ctx, own)
	}))
}

func asksForARecentSignInToLink(ctx context.Context, server serverWithProviders, database *databases.Database) error {
	member, err := server.member().openSession(ctx)

	return errors.Join(
		err, server.age(ctx, database, sessionStarts, 9),
		server.link(ctx, member, server.onGoogle("ada")).Is(http.StatusCreated),
		server.age(ctx, database, sessionStarts, 1),
		needsARecentSignIn(server.link(ctx, member, server.onApple("ada"))), member.hasLinks(ctx, "google"),
	)
}

// removesLinksWithThePassword signs in with the account that was linked: it is now the one of somebody else.
func removesLinksWithThePassword(ctx context.Context, server serverWithProviders) error {
	google, apple := server.onGoogle("ada"), server.onApple("ada")
	member, err := server.member().openSession(ctx)

	if err = errors.Join(
		err, server.link(ctx, member, google).Is(http.StatusCreated), server.link(ctx, member, apple).Is(http.StatusCreated),
		member.chooseReplacementPassword(ctx).Is(http.StatusNoContent),
	); err != nil {
		return err
	}

	member, err = server.userWithPassword(memberEmail, replacementPassword).openSession(ctx)

	if err = errors.Join(
		err, member.hasLinks(ctx), server.signInAs(ctx, google).Is(http.StatusCreated), member.hasSessions(ctx, 1),
		server.link(ctx, member, server.onApple("grace")).Is(http.StatusCreated), server.resetForgottenPassword(ctx),
	); err != nil {
		return err
	}

	member, err = server.userWithPassword(memberEmail, replacementPassword).openSession(ctx)

	return errors.Join(err, member.hasLinks(ctx))
}

// refusesUnlinkedAccounts has no line for Apple, but the settings of Apple.
func refusesUnlinkedAccounts(ctx context.Context, server serverWithProviders) error {
	who := server.onGoogle("ada")
	stranger := server.signInAs(ctx, who.withEmail(gmail))
	member, err := server.member().openSession(ctx)

	return errors.Join(
		err, stranger.RefusesWith(http.StatusUnauthorized, "account_not_linked"),
		server.signInAs(ctx, server.onApple("ada")).Refuses(http.StatusUnauthorized),
		server.link(ctx, member, server.onApple("ada")).Refuses(http.StatusUnauthorized),
		server.createUser(ctx, field("email", gmail), field("password", program.UserPassword)),
		server.link(ctx, member, who).Is(http.StatusCreated), server.signInAs(ctx, who).Is(http.StatusCreated),
		member.hasSessions(ctx, 2),
	)
}

// linksToOneAccountAtOnce signs in as somebody else first: the core has then read the keys.
func linksToOneAccountAtOnce(ctx context.Context, server serverWithProviders) error {
	const timesPerUser = 4

	who := server.onGoogle("ada")
	first := server.signInAs(ctx, server.onGoogle("grace")).Is(http.StatusCreated)
	member, err := server.member().openSession(ctx)
	teammate, teammateErr := server.addTeammate(ctx)
	sends := make(chan func() api.Answer, 2*timesPerUser)

	for number := range cap(sends) {
		token, tokenErr := server.receiveToken(ctx, who)
		if tokenErr != nil {
			return tokenErr
		}

		owner := []user{member, teammate}[number%2]
		sends <- func() api.Answer { return owner.sendLink(ctx, token) }
	}

	// The core can take the link of the same user again, or refuse it.
	_, sendErr := countOf(
		atOnce(cap(sends), func() api.Answer { return (<-sends)() }),
		http.StatusCreated, http.StatusConflict, http.StatusServiceUnavailable,
	)
	links, listErr := listOf[linkView](ctx, member, accountLinks)
	others, othersErr := listOf[linkView](ctx, teammate, accountLinks)

	err = errors.Join(first, err, teammateErr, sendErr, listErr, othersErr)
	if err == nil && len(links)+len(others) != 1 {
		err = fmt.Errorf("the same account of Google has %d links to a user, and %d to another", len(links), len(others))
	}

	return err
}
