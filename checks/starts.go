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
		{Says: "refuses to start without a setting that production needs", Rules: []string{"P2"}, Step: 3, Run: refusesAMissingSetting},
		{Says: "refuses to start with a wrong setting, and says what to write", Rules: []string{"P2", "O15", "A6"}, Step: 3, Run: refusesAWrongSetting},
		{Says: "treats an environment that it does not know as production", Rules: []string{"P2"}, Step: 3, Run: treatsTheUnknownAsProduction},
		{Says: "asks for no proxy on the machine of a developer", Rules: []string{"P2"}, Step: 3, Run: startsOnAMachine},
		{Says: "never writes the password of the database", Rules: []string{"P3", "O6", "X2"}, Step: 3, Run: hidesTheDatabasePassword},
		{Says: "answers on /health/live, and writes no log for it", Rules: []string{"P10", "O3"}, Step: 3, Run: saysThatItLives},
	}
}

func refusesAMissingSetting(ctx context.Context, bench Bench) error {
	return each(map[string]string{
		"no database": "DATABASE_URL",
		"no proxies":  "TRUSTED_PROXIES",
	}, func(name string) error {
		return refusal{program.Settings{name: ""}, []string{name}}.check(ctx, bench)
	})
}

func refusesAWrongSetting(ctx context.Context, bench Bench) error {
	return each(map[string]refusal{
		"level that does not exist": {program.Settings{"LOG_LEVEL": "loud"}, []string{"LOG_LEVEL", "loud", "debug", "info", "warn", "error"}},
		"port that is a word":       {program.Settings{"PORT": "web"}, []string{"PORT", "web", "65535"}},
		"port that is too high":     {program.Settings{"PORT": "65536"}, []string{"PORT", "65536", "65535"}},
		"port 0":                    {program.Settings{"PORT": "0"}, []string{"PORT", "65535"}},
		"database that is unknown":  {program.Settings{"DATABASE_URL": "oracle://localhost/shop"}, []string{"DATABASE_URL", "sqlite", "mysql", "postgresql"}},
		"proxy that is a word":      {program.Settings{"TRUSTED_PROXIES": "proxy"}, []string{"TRUSTED_PROXIES", "none"}},
	}, func(expected refusal) error {
		return expected.check(ctx, bench)
	})
}

func treatsTheUnknownAsProduction(ctx context.Context, bench Bench) error {
	return refusal{program.Settings{"ENVIRONMENT": "staging", "TRUSTED_PROXIES": ""}, []string{"TRUSTED_PROXIES"}}.check(ctx, bench)
}

func startsOnAMachine(ctx context.Context, bench Bench) error {
	run := onServer(program.Settings{"ENVIRONMENT": "local", "TRUSTED_PROXIES": ""}, func(ctx context.Context, server *program.Server) error {
		return api.Client{Address: server.Address}.Get(ctx, countries+"FR").Is(http.StatusOK)
	})

	return run(ctx, bench)
}

func hidesTheDatabasePassword(ctx context.Context, bench Bench) error {
	wrong := program.Settings{"DATABASE_URL": "oracle://shop:" + databasePassword + "@localhost/shop"}

	output, err := refusal{wrong, []string{"DATABASE_URL"}}.output(ctx, bench)
	if strings.Contains(output, databasePassword) {
		return errors.New("the refusal shows the password of the database")
	}

	return err
}

func saysThatItLives(ctx context.Context, bench Bench) error {
	answer := bench.API().Get(ctx, "/health/live")
	if answer.Failure() != nil || answer.Status >= http.StatusMultipleChoices {
		return errors.Join(answer.Failure(), answer.Wrong("the status is %d", answer.Status))
	}

	// This one is written: once it is there, a line for the first one would be there too.
	next := bench.API().Get(ctx, countries+"FR")
	if _, err := bench.Server.Output.Of(ctx, next.RequestID); err != nil {
		return err
	}

	lines, err := bench.Server.Output.Lines()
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
