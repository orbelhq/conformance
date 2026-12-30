package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

const databasePassword = "s3cret-of-the-database"

func starts() []Check {
	return []Check{
		{Says: "refuses to start without a setting that production needs",
			Rules: []string{"P2"}, Step: 3, Run: refusesAMissingSetting},
		{Says: "refuses to start with a wrong setting, and says what to write",
			Rules: []string{"P2", "O15", "A6"}, Step: 3, Run: refusesAWrongSetting},
		{Says: "treats an environment that it does not know as production",
			Rules: []string{"P2"}, Step: 3, Run: treatsTheUnknownAsProduction},
		{Says: "asks for no proxy on the machine of a developer",
			Rules: []string{"P2"}, Step: 3, Run: startsLocallyWithoutProxies},
		{Says: "starts a project that has no domain yet",
			Rules: []string{"L23"}, Step: 6, Run: onWitnessIn("empty", onSQLiteProject(startsWithoutDomain))},
		{Says: "answers no request before it has checked the project",
			Rules: []string{"Y1"}, Step: 6, Run: stopsWithoutAnswering("closed-route")},
		{Says: "never writes the password of the database",
			Rules: []string{"P3", "O6", "X2"}, Step: 3, Run: hidesTheDatabasePassword},
		{Says: "answers on /health/live, and writes no log for it",
			Rules: []string{"P10", "O3"}, Step: 3, Run: answersHealthChecks},
	}
}

// startsWithoutDomain runs the project that `orbel new` gives, on a server and on the machine of a developer.
func startsWithoutDomain(ctx context.Context, own project) error {
	return checkEach(map[string]string{
		"on a server": "production",
		"locally":     "local",
	}, func(environment string) error {
		return own.withServer(ctx, program.Settings{"ENVIRONMENT": environment},
			func(ctx context.Context, server projectServer) error {
				return errors.Join(
					checkAlive(server.client.Get(ctx, "/health/live")),
					server.client.Get(ctx, "/").RefusesWith(http.StatusNotFound, "route_not_found"),
				)
			})
	})
}

func refusesAMissingSetting(ctx context.Context, witness Witness) error {
	return checkEach(map[string]string{
		"no database": "DATABASE_URL",
		"no proxies":  "TRUSTED_PROXIES",
	}, func(name string) error {
		return startRefusal{program.Settings{name: ""}, []string{name}}.check(ctx, witness)
	})
}

func refusesAWrongSetting(ctx context.Context, witness Witness) error {
	return checkEach(map[string]startRefusal{
		"level that does not exist": {
			program.Settings{"LOG_LEVEL": "loud"},
			[]string{"LOG_LEVEL", "loud", "debug", "info", "warn", "error"},
		},
		"port that is a word":   {program.Settings{"PORT": "web"}, []string{"PORT", "web", "65535"}},
		"port that is too high": {program.Settings{"PORT": "65536"}, []string{"PORT", "65536", "65535"}},
		"port 0":                {program.Settings{"PORT": "0"}, []string{"PORT", "65535"}},
		"database that is unknown": {
			program.Settings{"DATABASE_URL": "oracle://localhost/shop"},
			[]string{"DATABASE_URL", "sqlite", "mysql", "postgresql"},
		},
		"failures sent to a word": {program.Settings{"SENTRY_DSN": "glitchtip"}, []string{"SENTRY_DSN"}},
		"traces sent to a word": {
			program.Settings{"OTEL_EXPORTER_OTLP_ENDPOINT": "tempo"}, []string{"OTEL_EXPORTER_OTLP_ENDPOINT"},
		},
		"proxy that is a word": {program.Settings{"TRUSTED_PROXIES": "proxy"}, []string{"TRUSTED_PROXIES", "none"}},
	}, func(expected startRefusal) error {
		return expected.check(ctx, witness)
	})
}

func treatsTheUnknownAsProduction(ctx context.Context, witness Witness) error {
	return startRefusal{
		program.Settings{"ENVIRONMENT": "staging", "TRUSTED_PROXIES": ""},
		[]string{"TRUSTED_PROXIES"},
	}.check(ctx, witness)
}

func startsLocallyWithoutProxies(ctx context.Context, witness Witness) error {
	run := onServer(
		program.Settings{"ENVIRONMENT": "local", "TRUSTED_PROXIES": ""},
		func(ctx context.Context, server *program.Server) error {
			return api.Client{Address: server.Address}.Get(ctx, countries+"FR").Is(http.StatusOK)
		},
	)

	return run(ctx, witness)
}

func hidesTheDatabasePassword(ctx context.Context, witness Witness) error {
	wrong := program.Settings{"DATABASE_URL": "oracle://shop:" + databasePassword + "@localhost/shop"}

	output, err := startRefusal{wrong, []string{"DATABASE_URL"}}.output(ctx, witness)
	if strings.Contains(output, databasePassword) {
		return errors.New("the refusal shows the password of the database")
	}

	return err
}

// checkAlive accepts every status of success: the rules do not choose one for /health/live.
func checkAlive(answer api.Answer) error {
	if err := answer.Failure(); err != nil {
		return err
	}

	if answer.Status < http.StatusOK || answer.Status >= http.StatusMultipleChoices {
		return answer.Wrong("the status is %d, expected a success", answer.Status)
	}

	return nil
}

func answersHealthChecks(ctx context.Context, witness Witness) error {
	answer := witness.API().Get(ctx, "/health/live")
	if err := checkAlive(answer); err != nil {
		return err
	}

	// This one is written: once it is there, a line for the first one would be there too.
	next := witness.API().Get(ctx, countries+"FR")
	if _, err := witness.Server.Output.WaitForRequestLines(ctx, next.RequestID); err != nil {
		return err
	}

	lines, err := witness.Server.Output.Lines()
	if err != nil {
		return err
	}

	for _, line := range lines {
		if line["request_id"] == answer.RequestID {
			return fmt.Errorf("a healthy answer wrote a log: %v", line)
		}
	}

	return nil
}
