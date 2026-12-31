package checks

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"strings"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

const (
	// signInsPerAddress is small: half of it, plus one try, stays under signInsPerEmailAndAddress.
	signInsPerAddress = 12

	codeOfNobody = "00000000"
)

// wrongSignIn tries to sign in from an address, in a way that the core refuses.
type wrongSignIn func(ctx context.Context, address string) api.Answer

func signInsPerAddressSettings() program.Settings {
	return program.Settings{"TRUSTED_PROXIES": "127.0.0.1", "SIGN_INS_PER_IP": fmt.Sprint(signInsPerAddress)}
}

// sharedSignInLimits checks that a password and another way to sign in use up the same tries of an address.
func sharedSignInLimits() []Check {
	withPasskeys := signInsPerAddressSettings()
	maps.Copy(withPasskeys, passkeySettings())

	return []Check{
		{Says: "counts the passwords and the codes of an address together",
			Rules: []string{"J5"}, Step: 11, Run: onAuthServer(signInsPerAddressSettings(), limitsPasswordsAndCodes)},
		{Says: "counts the passwords and the PINs of an address together",
			Rules: []string{"J5"}, Step: 11,
			Run: onPINWitness(onSQLiteProject(withAuthServer(signInsPerAddressSettings(), limitsPasswordsAndPINs)))},
		{Says: "counts the passwords and the passkeys of an address together",
			Rules: []string{"J5"}, Step: 11,
			Run: onPasskeyWitness(onSQLiteProject(withAuthServer(withPasskeys, limitsPasswordsAndPasskeys)))},
	}
}

func (s *sharedProviders) sharedSignInLimits() []Check {
	change := func(settings program.Settings) { maps.Copy(settings, signInsPerAddressSettings()) }

	return []Check{
		{Says: "counts the passwords and the tokens of Google and Apple of an address together",
			Rules: []string{"J5"}, Step: 11,
			Run: onProviderWitness(onSQLiteProject(s.withChangedServer(change, limitsPasswordsAndTokens)))},
	}
}

func limitsPasswordsAndCodes(ctx context.Context, server authServer) error {
	return server.countsWithPasswords(ctx, func(ctx context.Context, address string) api.Answer {
		id, err := textOf(server.askForCodeFrom(ctx, address, otps, newStranger()), http.StatusAccepted, "id")
		if err != nil {
			return api.Failed(err)
		}

		return server.postFrom(ctx, address, otpSessions, receivedCode{id, codeOfNobody}.body())
	}, isWrongCode)
}

// limitsPasswordsAndPINs sends a key that no device has: 5 errors erase the PIN of a real one.
func limitsPasswordsAndPINs(ctx context.Context, server authServer) error {
	_, device, err := server.addPIN(ctx)
	if err != nil {
		return err
	}

	device.Key = strings.Repeat("0", len(device.Key))

	return server.countsWithPasswords(ctx, func(ctx context.Context, address string) api.Answer {
		return server.postFrom(ctx, address, pinSessions, device.body())
	}, isWrongPIN)
}

func limitsPasswordsAndPasskeys(ctx context.Context, server authServer) error {
	_, passkey, err := server.addPasskey(ctx)
	if err != nil {
		return err
	}

	forged, err := passkey.Forge()
	if err != nil {
		return err
	}

	return server.countsWithPasswords(ctx, func(ctx context.Context, address string) api.Answer {
		request, requestErr := server.requestPasskeySignIn(ctx)
		credential, signErr := forged.Sign(request.read.SignIn())

		if err := errors.Join(requestErr, signErr); err != nil {
			return api.Failed(err)
		}

		return addressedCaller{server.client, address}.send(ctx, request.signedBy(credential))
	}, isWrongPasskey)
}

// limitsPasswordsAndTokens sends a token of Google, then one of Apple, and begins again.
func limitsPasswordsAndTokens(ctx context.Context, server serverWithProviders) error {
	next, following := server.onApple("ada"), server.onGoogle("ada")

	return server.countsWithPasswords(ctx, func(ctx context.Context, address string) api.Answer {
		next, following = following, next

		token, err := next.tokenWith("not-a-nonce-of-the-core").Sign()
		if err != nil {
			return api.Failed(err)
		}

		return server.postFrom(ctx, address, providerSessions, tokenBody(token))
	}, isWrongToken)
}

// countsWithPasswords uses all the tries of an address, half with passwords and half with another way to sign in.
func (s authServer) countsWithPasswords(
	ctx context.Context, signIn wrongSignIn, isRefused func(api.Answer) error,
) error {
	var failures []error

	for range signInsPerAddress / 2 {
		failures = append(
			failures,
			hasWrongCredentials(s.sendStrangerPassword(ctx, oneAddress)), isRefused(signIn(ctx, oneAddress)),
		)
	}

	return errors.Join(append(
		failures,
		isRateLimited(s.sendStrangerPassword(ctx, oneAddress)), isRateLimited(signIn(ctx, oneAddress)),
		hasWrongCredentials(s.sendStrangerPassword(ctx, otherAddress)), isRefused(signIn(ctx, otherAddress)),
	)...)
}

func (s authServer) sendStrangerPassword(ctx context.Context, address string) api.Answer {
	return s.userWithPassword(newStranger(), wrongPassword).signInFrom(ctx, address)
}

func (s authServer) postFrom(ctx context.Context, address, path, body string) api.Answer {
	return addressedCaller{s.client, address}.send(ctx, api.Request{Method: http.MethodPost, Path: path, Body: body})
}

// newStranger is an email that nobody has.
func newStranger() string { return strings.ToLower(randomText()) + "@example.com" }
