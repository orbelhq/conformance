package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"
)

// passkeyView is one passkey, as its user sees it.
type passkeyView struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	CreatedAt  time.Time  `json:"createdAt"`
	LastUsedAt *time.Time `json:"lastUsedAt"`
}

func (u user) onlyPasskey(ctx context.Context) (passkeyView, error) {
	listed, err := listOf[passkeyView](ctx, u, passkeys)
	if err != nil {
		return passkeyView{}, err
	}

	if len(listed) != 1 || listed[0].ID == "" || listed[0].Name != nameOfPasskey {
		return passkeyView{}, fmt.Errorf("the passkeys of a user who has one are %+v", listed)
	}

	return listed[0], nil
}

// showsTheUseOfAPasskey compares the answer to the addition with the list.
func showsTheUseOfAPasskey(ctx context.Context, server authServer) error {
	member, err := server.member().openSession(ctx)
	if err != nil {
		return err
	}

	var added passkeyView

	passkey, answer := member.addChangedPasskey(ctx, unchanged)
	err = answer.Read(http.StatusCreated, &added)
	unused, listErr := member.onlyPasskey(ctx)

	if err = errors.Join(err, listErr, added.isUnused(), unused.isUnused()); err != nil {
		return err
	}

	err = server.signInWithPasskey(ctx, passkey).Is(http.StatusCreated)
	used, usedErr := member.onlyPasskey(ctx)

	if err = errors.Join(err, usedErr); err != nil {
		return err
	}

	if !added.isSameAs(unused) || !added.isSameAs(used) || used.LastUsedAt == nil || !isAboutNow(*used.LastUsedAt) {
		return fmt.Errorf("the passkey was added as %+v, then shown as %+v, and as %+v once used", added, unused, used)
	}

	return nil
}

// isSameAs leaves room for a database that keeps the seconds only.
func (p passkeyView) isSameAs(other passkeyView) bool {
	return p.ID == other.ID && p.CreatedAt.Sub(other.CreatedAt).Abs() <= time.Second
}

func (p passkeyView) isUnused() error {
	if p.Name != nameOfPasskey || p.LastUsedAt != nil || !isAboutNow(p.CreatedAt) {
		return fmt.Errorf("a passkey that was just added, and never used, is %+v", p)
	}

	return nil
}

func isAboutNow(moment time.Time) bool {
	return time.Since(moment).Abs() < time.Minute
}
