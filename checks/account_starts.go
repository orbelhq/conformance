package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/program"
)

func accountStarts() []Check {
	closedRoute := startRefusal{says: []string{"/v1/secrets", "ublic", "add auth"}}
	unlimited := startRefusal{says: []string{"/v1/sessions", "ttempts"}}

	return []Check{
		{Says: "has no address for the sessions when no action opens one",
			Rules: []string{"J20"}, Step: 6, Run: hasNoSessionAddresses},
		{Says: "has no table for the sessions when no action opens one",
			Rules: []string{"J20"}, Step: 6, Run: onDatabase(databases.PostgreSQL(postgreSQL), hasNoSessionTable)},
		{Says: "refuses to start with a closed route when nobody can sign in",
			Rules: []string{"J22"}, Step: 6, Run: refusesFaultyWitness("closed-route", closedRoute)},
		{Says: "refuses to start when a public route opens sessions and does not limit the attempts",
			Rules: []string{"J5"}, Step: 6, Run: refusesFaultyWitness("unlimited-sign-in", unlimited)},
		{Says: "refuses to start when a route names a guard that is not one",
			Rules: []string{"J53"}, Step: 6, Run: refusesFaultyWitness("not-a-guard", startRefusal{says: []string{"TeamOnly"}})},
		{Says: "refuses to start when a class that is not an action receives the sessions",
			Rules: []string{"J15"}, Step: 6, Run: refusesFaultyWitness(
				"sessions-outside-action", startRefusal{says: []string{"SessionOpener"}},
			)},
		{Says: "refuses to start with a wrong setting of the sessions",
			Rules: []string{"J3", "J5", "J12", "J16", "L9"}, Step: 6, Run: onAccountWitness(refusesWrongSettings)},
		{Says: "runs no command with a wrong setting of the sessions",
			Rules: []string{"L9"}, Step: 6, Run: onAccountWitness(onSQLiteProject(refusesCommandsWithAWrongSetting))},
		{Says: "warns about a setting whose name is almost right",
			Rules: []string{"L9"}, Step: 6, Run: onAccountServer(program.Settings{"SESION_STORE": "redis"}, warnsAboutTheName)},
	}
}

func hasNoSessionAddresses(ctx context.Context, witness Witness) error {
	visitor := user{client: witness.API(), email: memberEmail, password: wrongPassword}

	return errors.Join(
		visitor.signIn(ctx).RefusesWith(http.StatusNotFound, "route_not_found"),
		visitor.send(ctx, http.MethodGet, sessions, "").RefusesWith(http.StatusNotFound, "route_not_found"),
		visitor.send(ctx, http.MethodDelete, currentSession, "").RefusesWith(http.StatusNotFound, "route_not_found"),
		visitor.send(ctx, http.MethodDelete, sessions+"/01a2bebf-bad9-7eff-9eb7-f547342e8c61", "").
			RefusesWith(http.StatusNotFound, "route_not_found"),
	)
}

func hasNoSessionTable(ctx context.Context, witness Witness, database *databases.Database) error {
	return onServer(
		program.Settings{"DATABASE_URL": database.Address()},
		func(ctx context.Context, _ *program.Server) error {
			tables, err := database.Run(ctx, "SELECT tablename FROM pg_tables WHERE schemaname NOT IN ('pg_catalog')")
			if err == nil && (!strings.Contains(tables, "parcels") || strings.Contains(tables, "session")) {
				err = fmt.Errorf("expected the table parcels, and none for the sessions: %s", tables)
			}

			return err
		},
	)(ctx, witness)
}

func refusesWrongSettings(ctx context.Context, witness Witness) error {
	return checkEach(map[string]startRefusal{
		"an unknown store": {
			program.Settings{"SESSION_STORE": misplacedValue},
			[]string{"SESSION_STORE", "database"},
		},
		"far more than a year": {program.Settings{"SESSION_DAYS": misplacedNumber}, []string{"SESSION_DAYS", "365"}},
		"days that are a word": {program.Settings{"SESSION_DAYS": misplacedValue}, []string{"SESSION_DAYS", "365"}},
		"no day":               {program.Settings{"SESSION_DAYS": "0"}, []string{"SESSION_DAYS", "365"}},
		"more than a year":     {program.Settings{"SESSION_DAYS": "366"}, []string{"SESSION_DAYS", "365"}},
		"sessions that are a word": {
			program.Settings{"SESSIONS_PER_USER": misplacedValue},
			[]string{"SESSIONS_PER_USER", "10"},
		},
		"no session":               {program.Settings{"SESSIONS_PER_USER": "0"}, []string{"SESSIONS_PER_USER", "10"}},
		"too many sessions":        {program.Settings{"SESSIONS_PER_USER": "10001"}, []string{"SESSIONS_PER_USER", "10"}},
		"sign ins that are a word": {program.Settings{"SIGN_INS_PER_IP": misplacedValue}, []string{"SIGN_INS_PER_IP"}},
	}, func(wrong startRefusal) error {
		wrong.settings["ENCRYPTION_KEY"] = encryptionKey("a")

		return wrong.check(ctx, witness)
	})
}

func refusesCommandsWithAWrongSetting(ctx context.Context, own project) error {
	own.settings["ENCRYPTION_KEY"] = encryptionKey("a")
	own.settings["SESSION_DAYS"] = "0"

	return errors.Join(
		own.refuses(ctx, "SESSION_DAYS", program.Migrate),
		own.refuses(ctx, "SESSION_DAYS", program.CreateMember),
	)
}

func warnsAboutTheName(ctx context.Context, server accountServer) error {
	// A core can write its logs a little later: the line of a request comes after those of the start.
	greeting := server.client.Post(ctx, publicGreetings, "")
	if _, err := server.process.Output.WaitForRequestLines(ctx, greeting.RequestID); err != nil {
		return err
	}

	lines, err := server.process.Output.Lines()
	if err != nil {
		return err
	}

	for _, line := range lines {
		text := fmt.Sprint(line)
		if line.Is("settings.unknown", "warn") && strings.Contains(text, "SESION_STORE") &&
			strings.Contains(text, "SESSION_STORE") {
			return nil
		}
	}

	return errors.New("no settings.unknown line at the level warn names SESION_STORE and SESSION_STORE")
}
