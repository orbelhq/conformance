package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/orbelhq/conformance/api"
)

const linksPerUser = 20

func (s *sharedProviders) linkLimits() []Check {
	return s.onEachDatabase(
		Check{Says: "keeps 20 accounts of Google and Apple for a user, even when more arrive together",
			Rules: []string{"J50"}, Step: 11},
		keepsTwentyLinks,
	)
}

// keepsTwentyLinks has room for one more when 10 arrive together.
func keepsTwentyLinks(ctx context.Context, server serverWithProviders) error {
	const room, together = 1, 10

	first := server.onGoogle(randomText())

	member, err := server.member().openSession(ctx)
	if err = errors.Join(
		err, server.link(ctx, member, first).Is(http.StatusCreated), server.fillsLinks(ctx, member, linksPerUser-room-1),
	); err != nil {
		return err
	}

	answers, err := server.linkAtOnce(ctx, member, together)
	if err != nil {
		return err
	}

	added, err := countOf(answers, http.StatusCreated, http.StatusConflict, http.StatusServiceUnavailable)
	if added > room {
		return errors.Join(err, fmt.Errorf("the user has room for %d links, and added %d", room, added))
	}

	for _, answer := range answers {
		if answer.Status == http.StatusConflict {
			err = errors.Join(err, hasTooManyLinks(answer))
		}
	}

	return errors.Join(
		err, server.fillsLinks(ctx, member, room-added),
		hasTooManyLinks(server.link(ctx, member, server.onGoogle(randomText()))),
		hasTooManyLinks(server.link(ctx, member, server.onApple(randomText()))),
		server.signInAs(ctx, first).Is(http.StatusCreated),
	)
}

func hasTooManyLinks(answer api.Answer) error {
	return answer.RefusesWith(http.StatusConflict, "too_many_account_links")
}

// newLinks gives accounts that nobody has, of Google and of Apple in turn.
func (s serverWithProviders) newLinks(count int) []identity {
	all := make([]identity, count)
	for number := range all {
		all[number] = s.onGoogle(randomText())

		if number%2 == 1 {
			all[number] = s.onApple(randomText())
		}
	}

	return all
}

// fillsLinks links new accounts one by one.
func (s serverWithProviders) fillsLinks(ctx context.Context, owner user, missing int) error {
	var failures []error
	for _, who := range s.newLinks(missing) {
		failures = append(failures, s.link(ctx, owner, who).Is(http.StatusCreated))
	}

	return errors.Join(failures...)
}

// linkAtOnce has every token before the first one leaves.
func (s serverWithProviders) linkAtOnce(ctx context.Context, owner user, count int) ([]api.Answer, error) {
	tokens := make(chan string, count)

	for _, who := range s.newLinks(count) {
		token, err := s.receiveToken(ctx, who)
		if err != nil {
			return nil, err
		}

		tokens <- token
	}

	return atOnce(count, func() api.Answer { return owner.sendLink(ctx, <-tokens) }), nil
}
