package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

const (
	gmail       = "ada.of.the.dinners@gmail.com"
	iCloud      = "ada.of.the.dinners@icloud.com"
	hiddenEmail = "x7k2m9@privaterelay.appleid.com"
	workEmail   = "ada@dinners.example"
	workplace   = "dinners.example"
)

// firstSignIns checks the accounts that a first token creates.
func (s *sharedProviders) firstSignIns() []Check {
	return slices.Concat(
		[]Check{
			{Says: "opens no existing account to a new account of Google or Apple that has the same email",
				Rules: []string{"J33", "J50"}, Step: 11, Run: s.onServer(opensNoAccountByItsEmail)},
			{Says: "keeps the email of a mailbox that Google or Apple holds itself",
				Rules: []string{"J50"}, Step: 11, Run: s.onServer(keepsTrustedEmails)},
			{Says: "neither keeps nor compares an email that the company of the token does not hold itself",
				Rules: []string{"J33", "J50"}, Step: 11, Run: s.onServer(ignoresOtherEmails)},
		},
		s.onEachDatabase(
			Check{Says: "knows an account of Google or Apple by its subject, whatever its email becomes",
				Rules: []string{"J50"}, Step: 11},
			knowsAnAccountByItsSubject,
		),
		s.onEachDatabase(
			Check{Says: "creates one account when several first tokens of the same person arrive together",
				Rules: []string{"J50"}, Step: 11},
			createsOneAccountPerSubject,
		),
	)
}

func knowsAnAccountByItsSubject(ctx context.Context, server serverWithProviders) error {
	first, err := server.openSessionAs(ctx, server.onGoogle("ada").withEmail(gmail))
	again, againErr := server.openSessionAs(ctx, server.onGoogle("ada").withEmail("another."+gmail))
	other, otherErr := server.openSessionAs(ctx, server.onGoogle("ADA"))
	atApple, appleErr := server.openSessionAs(ctx, server.onApple("ada"))

	if err = errors.Join(err, againErr, otherErr, appleErr); err != nil {
		return err
	}

	return errors.Join(
		first.hasSessions(ctx, 2), again.hasSessions(ctx, 2), other.hasSessions(ctx, 1), atApple.hasSessions(ctx, 1),
	)
}

func opensNoAccountByItsEmail(ctx context.Context, server serverWithProviders) error {
	return checkEach(map[string]identity{
		"gmail": server.onGoogle("one").withEmail(gmail), "icloud": server.onApple("two").withEmail(iCloud),
		"the company of the person": server.onGoogle("three").withCompanyEmail(workEmail, workplace),
	}, func(who identity) error {
		email := fmt.Sprint(who.email["email"])
		err := server.createUser(ctx, field("email", email), field("password", program.UserPassword))
		owner, signInErr := server.userWithPassword(email, program.UserPassword).openSession(ctx)

		if err = errors.Join(err, signInErr, isExistingAccount(server.signInAs(ctx, who))); err != nil {
			return err
		}

		return errors.Join(
			owner.hasSessions(ctx, 1), owner.hasLinks(ctx),
			server.link(ctx, owner, who).Is(http.StatusCreated), server.signInAs(ctx, who).Is(http.StatusCreated),
			owner.hasSessions(ctx, 2),
		)
	})
}

func isExistingAccount(answer api.Answer) error {
	return answer.RefusesWith(http.StatusConflict, "account_exists")
}

// keepsTrustedEmails asks the project for another user with the same email.
func keepsTrustedEmails(ctx context.Context, server serverWithProviders) error {
	return checkEach(map[string]identity{
		"gmail": server.onGoogle("one").withEmail(gmail), "icloud": server.onApple("two").withEmail(iCloud),
		"the hidden email of Apple": server.onApple("three").withEmail(hiddenEmail),
		"the company of the person": server.onGoogle("four").withCompanyEmail(workEmail, workplace),
	}, func(who identity) error {
		return errors.Join(server.signInAs(ctx, who).Is(http.StatusCreated),
			server.createUserWithEmailOf(ctx, who).Refuses(http.StatusConflict))
	})
}

func (s serverWithProviders) createUserWithEmailOf(ctx context.Context, who identity) api.Answer {
	return s.client.Post(ctx, users, objectOf(field("email", fmt.Sprint(who.email["email"]))))
}

func ignoresOtherEmails(ctx context.Context, server serverWithProviders) error {
	unverified := server.onGoogle("two").withCompanyEmail(workEmail, workplace)
	unverified.email["email_verified"] = false

	return checkEach(map[string]identity{
		"another mailbox":                   server.onGoogle("one").withEmail("ada@elsewhere.example"),
		"a company, and nothing checked it": unverified,
		"another mailbox, for Apple":        server.onApple("three").withEmail("grace@elsewhere.example"),
		"a mailbox of Google, for Apple":    server.onApple("four").withEmail(gmail),
		"a mailbox of Apple, for Google":    server.onGoogle("five").withEmail(iCloud),
	}, func(who identity) error {
		newcomer := who
		newcomer.subject += "-later"

		return errors.Join(
			server.signInAs(ctx, who).Is(http.StatusCreated),
			server.createUserWithEmailOf(ctx, who).Is(http.StatusCreated),
			server.signInAs(ctx, newcomer).Is(http.StatusCreated),
		)
	})
}

// createsOneAccountPerSubject signs in as somebody else first: the core has then read the keys.
func createsOneAccountPerSubject(ctx context.Context, server serverWithProviders) error {
	const times = 6

	who := server.onGoogle("ada").withEmail(gmail)
	tokens := make(chan string, times)

	if err := server.signInAs(ctx, server.onGoogle("grace")).Is(http.StatusCreated); err != nil {
		return err
	}

	for range times {
		token, err := server.receiveToken(ctx, who)
		if err != nil {
			return err
		}

		tokens <- token
	}

	opened, err := countOf(
		atOnce(times, func() api.Answer { return server.sendToken(ctx, <-tokens) }),
		http.StatusCreated, http.StatusServiceUnavailable,
	)
	owner, ownerErr := server.openSessionAs(ctx, who)

	return errors.Join(err, ownerErr, owner.hasSessions(ctx, opened+1))
}

// linkView is an account of Google or Apple that opens an account of the project.
type linkView struct {
	ID        string    `json:"id"`
	Provider  string    `json:"provider"`
	CreatedAt time.Time `json:"createdAt"`
}

// hasLinks compares the names of the providers, in any order.
func (u user) hasLinks(ctx context.Context, expected ...string) error {
	listed, err := listOf[linkView](ctx, u, accountLinks)

	var found []string

	for _, one := range listed {
		found = append(found, one.Provider)

		if one.ID == "" || !isAboutNow(one.CreatedAt) {
			err = errors.Join(err, fmt.Errorf("a new link is %+v", one))
		}
	}

	slices.Sort(found)

	if err == nil && !slices.Equal(found, expected) {
		err = fmt.Errorf("the linked accounts are %q, expected %q", found, expected)
	}

	return err
}
