package checks

import (
	"context"
	"errors"
	"maps"

	"github.com/orbelhq/conformance/openid"
	"github.com/orbelhq/conformance/program"
)

func (s *sharedProviders) providerStarts() []Check {
	return []Check{
		{Says: "refuses to start with Google or Apple and without a setting that they need, and names it",
			Rules: []string{"J49", "P2"}, Step: 11, Run: onProviderWitness(refusesMissingProviderSettings)},
		{Says: "starts without the key that Apple gives, on the machine of a developer",
			Rules: []string{"J49", "P2"}, Step: 11, Run: onProviderWitness(onSQLiteProject(
				s.withChangedServer(asADeveloperWithoutAppleKey, takesRightTokens)))},
	}
}

func asADeveloperWithoutAppleKey(settings program.Settings) {
	maps.Copy(settings, onDeveloperMachine())

	for _, name := range []string{"APPLE_TEAM_ID", "APPLE_KEY_ID", "APPLE_PRIVATE_KEY"} {
		delete(settings, name)
	}
}

func refusesMissingProviderSettings(ctx context.Context, witness Witness) error {
	var failures []error

	for _, missing := range []string{
		"GOOGLE_CLIENT_IDS", "APPLE_CLIENT_IDS", "APPLE_TEAM_ID", "APPLE_KEY_ID", "APPLE_PRIVATE_KEY",
	} {
		settings, err := providerStartSettings()
		delete(settings, missing)

		failures = append(failures, err, startRefusal{settings, []string{missing}}.check(ctx, witness))
	}

	return errors.Join(failures...)
}

// providerStartSettings are right, for a start that must refuse another thing.
func providerStartSettings() (program.Settings, error) {
	const closedService = "127.0.0.1:9"

	team, teamErr := openid.NewAppleTeam()
	own, err := providerSettings(team)
	settings := emailSettings(smtpsScheme, closedService)
	maps.Copy(settings, authSettings())
	maps.Copy(settings, withPrivateHost(own, closedService))

	return settings, errors.Join(teamErr, err)
}
