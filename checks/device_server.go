package checks

import (
	"context"
	"maps"
	"net/http"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

// deviceServer is a running server of the witness `auth/google-and-devices`. Its users sign in with Google, a phone, a
// passkey or a PIN.
type deviceServer struct {
	serverWithProviders

	company *calledService
}

// onDeviceServer gives a check its own server. Its worker runs, and sends the SMS.
func (s *sharedProviders) onDeviceServer(
	run func(context.Context, deviceServer) error,
) func(context.Context, Witness) error {
	return onWitnessIn("auth/google-and-devices", onSQLiteProject(s.withDeviceServer(run)))
}

func (s *sharedProviders) withDeviceServer(
	run func(context.Context, deviceServer) error,
) func(context.Context, project) error {
	return func(ctx context.Context, own project) error {
		company := startCalledService()
		defer company.Close()

		return s.withChangedServer(func(settings program.Settings) {
			maps.Copy(settings, withPrivateHost(settings, company.Listener.Addr().String()))
			maps.Copy(settings, passkeySettings())
			settings["ALPHA_SMS_URL"] = company.URL
		}, whileCodesLeave(func(ctx context.Context, server serverWithProviders) error {
			return run(ctx, deviceServer{server, company})
		}))(ctx, own)
	}
}

// addPhone adds a phone to the account that is open, which ends all its sessions.
func (s deviceServer) addPhone(ctx context.Context, owner user) error {
	server := smsServer{s.authServer, s.company}

	code, err := server.receiveSMS(ctx, ivorianPhone, func() api.Answer { return owner.askForNewPhone(ctx, ivorianPhone) })
	if err != nil {
		return err
	}

	return owner.confirmPhone(ctx, code).Is(http.StatusNoContent)
}
