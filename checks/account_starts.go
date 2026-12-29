package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/orbelhq/conformance/program"
)

// authenticationFileEnding is how the name of the file that opens the accounts ends, before the letters of the language.
// Some languages write its first letter with a capital.
const authenticationFileEnding = "uthentication."

func accountStarts() []Check {
	forgotten := refusal{says: []string{"/v1/secrets", authenticationFileEnding, "ublic"}}
	double := refusal{settings: program.Settings{"AUTH_KEY": authKey}, says: []string{authenticationFileEnding}}

	return []Check{
		{Says: "has no account when the project does not ask for them", Rules: []string{"J20"}, Step: 6, Run: hasNoAccounts},
		{Says: "refuses to start with a closed route and no account", Rules: []string{"J22", "J20"}, Step: 6, Run: refusesTheProject("closed-route", forgotten)},
		{Says: "refuses to start when the project opens the accounts twice", Rules: []string{"J22"}, Step: 6, Run: refusesTheProject("double-password", double)},
		{Says: "refuses to start with accounts and a wrong AUTH_KEY", Rules: []string{"J22", "J44", "P2"}, Step: 6, Run: onAccountWitness(refusesWrongKeys)},
		{Says: "refuses to start with a wrong setting of the sessions", Rules: []string{"J3", "J5", "J12", "J16", "L9"}, Step: 6, Run: onAccountWitness(refusesWrongSettings)},
		{Says: "runs no word with a wrong setting of the sessions", Rules: []string{"L9"}, Step: 6, Run: onAccountWitness(onFile(refusesCommandsWithAWrongSetting))},
		{Says: "warns about a setting whose name is almost right", Rules: []string{"L9"}, Step: 6, Run: onAccountServer(program.Settings{"SESION_STORE": "redis"}, warnsAboutTheName)},
	}
}

func refusesTheProject(name string, expected refusal) func(context.Context, Bench) error {
	return func(ctx context.Context, bench Bench) error {
		return expected.check(ctx, faulty(bench, name))
	}
}

func hasNoAccounts(ctx context.Context, bench Bench) error {
	client := bench.API()

	return errors.Join(
		user{client: client, email: memberEmail, password: chosenPassword}.signIn(ctx).Refuses(http.StatusNotFound),
		client.Get(ctx, sessions).Refuses(http.StatusNotFound),
		client.Post(ctx, passwordChanges, "{}").Refuses(http.StatusNotFound),
		onFile(func(ctx context.Context, own project) error {
			// The word says how to have some.
			return own.refuses(ctx, authenticationFileEnding, program.CreateMember)
		})(ctx, bench),
	)
}

func refusesWrongKeys(ctx context.Context, bench Bench) error {
	return each(map[string]string{
		"no key":                   "",
		"31 characters":            authKey[:31],
		"nothing after the comma":  authKey + ",",
		"nothing before the comma": "," + authKey,
		"a short old key":          authKey + ",short",
	}, func(key string) error {
		output, err := refusal{settings: program.Settings{"AUTH_KEY": key}, says: []string{"AUTH_KEY"}}.output(ctx, bench)
		if strings.Contains(output, authKey[:31]) {
			err = errors.Join(err, errors.New("the refusal shows the key"))
		}

		return err
	})
}

func refusesWrongSettings(ctx context.Context, bench Bench) error {
	return each(map[string]refusal{
		"an unknown store":         {program.Settings{"SESSION_STORE": "memory"}, []string{"SESSION_STORE", "database", "redis"}},
		"redis without an address": {program.Settings{"SESSION_STORE": "redis"}, []string{"REDIS_URL"}},
		"no day":                   {program.Settings{"SESSION_DAYS": "0"}, []string{"SESSION_DAYS", "365"}},
		"more than a year":         {program.Settings{"SESSION_DAYS": "366"}, []string{"SESSION_DAYS", "365"}},
		"no session":               {program.Settings{"SESSIONS_PER_USER": "0"}, []string{"SESSIONS_PER_USER", "10"}},
		"too many sessions":        {program.Settings{"SESSIONS_PER_USER": "10001"}, []string{"SESSIONS_PER_USER", "10"}},
		"sign ins without number":  {program.Settings{"SIGN_INS_PER_IP": "many"}, []string{"SIGN_INS_PER_IP"}},
	}, func(wrong refusal) error {
		wrong.settings["AUTH_KEY"] = authKey

		return wrong.check(ctx, bench)
	})
}

func refusesCommandsWithAWrongSetting(ctx context.Context, own project) error {
	own.settings["AUTH_KEY"] = authKey
	own.settings["SESSION_DAYS"] = "0"

	return errors.Join(own.refuses(ctx, "SESSION_DAYS", program.Migrate), own.refuses(ctx, "SESSION_DAYS", program.CreateMember))
}

func warnsAboutTheName(ctx context.Context, server accountServer) error {
	// A core can write its logs a little later: the line of a request comes after those of the start.
	if _, err := server.process.Output.Of(ctx, server.client.Post(ctx, "/v1/greetings", "").RequestID); err != nil {
		return err
	}

	lines, err := server.process.Output.Lines()
	if err != nil {
		return err
	}

	for _, line := range lines {
		text := fmt.Sprint(line)
		if line["event.name"] == "settings.unknown" && line["level"] == "warn" && strings.Contains(text, "SESION_STORE") && strings.Contains(text, "SESSION_STORE") {
			return nil
		}
	}

	return errors.New("no settings.unknown line at the level warn names SESION_STORE and SESSION_STORE")
}
