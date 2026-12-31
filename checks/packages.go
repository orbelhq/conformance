package checks

import (
	"context"
	"errors"
	"net/http"
)

func packages() []Check {
	noPackage := startRefusal{says: []string{"auth"}}
	unread := startRefusal{says: []string{"penings"}}

	return []Check{
		{Says: "opens no address of a package that the project does not use, and asks for none of its settings",
			Rules: []string{"K10"}, Step: 11, OfAuthPackage: true,
			Run: onWitnessIn("unused-package", onSQLiteProject(ignoresThePackage))},
		{Says: "refuses to start when a line needs a package that is not installed, and names this package",
			Rules: []string{"K10"}, Step: 11, Run: refusesFaultyWitness("missing-package", noPackage)},
		{Says: "refuses to start with a file of EntryPoints that nobody reads, and names this file",
			Rules: []string{"K10"}, Step: 11, Run: refusesFaultyWitness("unread-file", unread)},
	}
}

// ignoresThePackage starts without AUTH_KEY, which the package auth needs to send a code or to ask for the MFA.
func ignoresThePackage(ctx context.Context, own project) error {
	return own.withServer(ctx, nil, func(ctx context.Context, server projectServer) error {
		var failures []error

		for _, address := range []string{
			"/v1/otps", "/v1/pin-sessions", "/v1/passkey-challenges", "/v1/id-token-nonces", "/v1/mfa-sessions",
		} {
			answer := server.client.Post(ctx, address, "{}")
			failures = append(failures, answer.RefusesWith(http.StatusNotFound, "route_not_found"))
		}

		return errors.Join(failures...)
	})
}
