package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/orbelhq/conformance/api"
)

// deviceChecks uses the project whose users have a phone, passkeys, PINs and accounts of Google.
func (s *sharedProviders) deviceChecks() []Check {
	return []Check{
		{Says: "names a passkey on its device after the email of the user, else the phone, else the ID",
			Rules: []string{"J48"}, Step: 11, Run: s.onDeviceServer(namesAPasskeyAfterItsUser)},
		{Says: "asks for more than a PIN to change a phone, a passkey or a linked account",
			Rules: []string{"J30"}, Step: 11, Run: s.onDeviceServer(asksForMoreThanAPIN)},
	}
}

func namesAPasskeyAfterItsUser(ctx context.Context, server deviceServer) error {
	err := smsServer{server.authServer, server.company}.givePhone(ctx, server.member(), canadianPhone)
	withBoth, bothErr := server.member().openSession(ctx)
	withPhone, phoneErr := server.openSessionWithPhone(ctx, server.onGoogle("ada"))
	withNeither, neitherErr := server.openSessionAs(ctx, server.onGoogle("grace"))

	if err = errors.Join(err, bothErr, phoneErr, neitherErr); err != nil {
		return err
	}

	return errors.Join(
		withBoth.hasPasskeysNamed(ctx, memberEmail), withPhone.hasPasskeysNamed(ctx, ivorianPhone),
		withNeither.hasPasskeysNamedByID(ctx, withBoth),
	)
}

// openSessionWithPhone creates a user who has a phone, and no email.
func (s deviceServer) openSessionWithPhone(ctx context.Context, who identity) (user, error) {
	created, err := s.openSessionAs(ctx, who)
	if err = errors.Join(err, s.addPhone(ctx, created)); err != nil {
		return created, err
	}

	return s.openSessionAs(ctx, who)
}

// nameOfNewPasskey is what the device shows beside the passkey.
func (u user) nameOfNewPasskey(ctx context.Context) (string, error) {
	request, err := u.requestNewPasskey(ctx)

	return request.read.User.Name, err
}

func (u user) hasPasskeysNamed(ctx context.Context, expected string) error {
	name, err := u.nameOfNewPasskey(ctx)
	if err == nil && name != expected {
		err = fmt.Errorf("the device names the passkey %q, expected %q", name, expected)
	}

	return err
}

// hasPasskeysNamedByID suspends the user that the name gives: only the right ID ends this session.
func (u user) hasPasskeysNamedByID(ctx context.Context, member user) error {
	name, err := u.nameOfNewPasskey(ctx)
	if err != nil {
		return err
	}

	if err = member.askTo(ctx, "suspend", name, "").Is(http.StatusNoContent); err != nil {
		return fmt.Errorf("the device names the passkey %q, which is not the ID of a user: %w", name, err)
	}

	return u.isSignedOut(ctx)
}

// asksForMoreThanAPIN also ends, in a session opened by PIN, what the session of the password began.
func asksForMoreThanAPIN(ctx context.Context, server deviceServer) error {
	member, device, err := server.addPIN(ctx)
	_, passkeyErr := member.addPasskey(ctx)
	linkErr := server.link(ctx, member, server.onGoogle("ada")).Is(http.StatusCreated)
	passkey, listErr := member.onlyPasskey(ctx)
	request, ceremony, requestErr := member.prepareNewPasskey(ctx)
	code, codeErr := smsServer{server.authServer, server.company}.receiveSMS(ctx, ivorianPhone, func() api.Answer {
		return member.askForNewPhone(ctx, ivorianPhone)
	})
	openedByPIN, signInErr := member.withTokenOf(server.signInWithPIN(ctx, device))

	if err = errors.Join(err, passkeyErr, linkErr, listErr, requestErr, codeErr, signInErr); err != nil {
		return err
	}

	return checkEach(map[string]api.Answer{
		"a new phone":       openedByPIN.askForNewPhone(ctx, canadianPhone),
		"a confirmed phone": openedByPIN.confirmPhone(ctx, code),
		"a new passkey":     openedByPIN.askForNewPasskey(ctx),
		"an added passkey":  openedByPIN.createPasskey(ctx, request, ceremony),
		"a removed passkey": openedByPIN.removePasskey(ctx, passkey.ID),
		"a new link":        server.link(ctx, openedByPIN, server.onGoogle("grace")),
		"a removed link":    openedByPIN.removeLinkTo(ctx, "google"),
	}, needsARecentSignIn)
}
