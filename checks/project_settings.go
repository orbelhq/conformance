package checks

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/orbelhq/conformance/program"
)

// misplacedValue is the secret of another setting, written on the wrong line.
const misplacedValue = "written-on-the-wrong-line"

// deliverySettings are what the witness read in its three settings.
type deliverySettings struct {
	URL      string `json:"url"`
	Attempts int    `json:"attempts"`
	IsTest   bool   `json:"isTest"`
}

func projectSettings() []Check {
	return []Check{
		{Says: "reads the settings of a project, and shows the value of none that it refuses",
			Rules: []string{"L9", "P2"}, Step: 6, Limit: 4 * time.Minute, Run: onProjectWithSettings(readsProjectSettings)},
		{Says: "refuses each command when a setting of the project is wrong",
			Rules: []string{"L9", "P2"}, Step: 13, Run: onProjectWithSettings(refusesEachCommand)},
	}
}

// onProjectWithSettings gives the project right settings.
func onProjectWithSettings(run func(context.Context, project) error) func(context.Context, Witness) error {
	return onWitnessIn("project-settings", onSQLiteProject(func(ctx context.Context, own project) error {
		own.settings["DELIVERY_URL"] = "https://deliveries.example.com"
		own.settings["DELIVERY_ATTEMPTS"] = "3"
		own.settings["DELIVERY_IS_TEST"] = "true"

		return run(ctx, own)
	}))
}

func readsProjectSettings(ctx context.Context, own project) error {
	return errors.Join(own.readsRightSettings(ctx), own.refusesWrongSettings(ctx))
}

func (p project) readsRightSettings(ctx context.Context) error {
	return checkEach(map[string]deliverySettings{
		"the least": {"https://deliveries.example.com", 1, true},
		"the most":  {"https://other.example.com", 5, false},
	}, func(expected deliverySettings) error {
		return p.withServer(ctx, program.Settings{
			"DELIVERY_URL":      expected.URL,
			"DELIVERY_ATTEMPTS": strconv.Itoa(expected.Attempts),
			"DELIVERY_IS_TEST":  strconv.FormatBool(expected.IsTest),
		}, func(ctx context.Context, server projectServer) error {
			var read deliverySettings

			answer := server.client.Get(ctx, "/v1/delivery-settings")

			err := answer.Read(http.StatusOK, &read)
			if err == nil && read != expected {
				err = answer.Wrong("the settings are not %+v", expected)
			}

			return err
		})
	})
}

func (p project) refusesWrongSettings(ctx context.Context) error {
	var failures []error

	for name, values := range map[string][]string{
		"DELIVERY_URL":      {""},
		"DELIVERY_ATTEMPTS": {"", "0", "6", "2.5", " 3", "3 ", "three", misplacedValue},
		"DELIVERY_IS_TEST":  {"", "1", "0", "yes", "True", " true", misplacedValue},
	} {
		for _, value := range values {
			failures = append(failures, p.refusesSetting(ctx, name, value))
		}
	}

	return errors.Join(failures...)
}

func (p project) refusesSetting(ctx context.Context, name, value string) error {
	p.settings = maps.Clone(p.settings)
	p.settings[name] = value

	says := []string{name}
	if value != "" {
		says = append(says, map[string][]string{"DELIVERY_ATTEMPTS": {"5"}, "DELIVERY_IS_TEST": {"true", "false"}}[name]...)
	}

	err := p.refusesWithoutTheValue(ctx, program.Serve, says...)
	if err != nil {
		err = fmt.Errorf("%s=%q: %w", name, value, err)
	}

	return err
}

// refusesWithoutTheValue waits a few seconds only: a server that accepts its settings never ends.
func (p project) refusesWithoutTheValue(ctx context.Context, command program.Command, says ...string) error {
	started, err := p.program.StartCommand(ctx, p.settings, command)
	if err != nil {
		return err
	}

	code, err := started.WaitForExit(ctx, refusalLimit)
	said := started.Output.Text()

	if err = errors.Join(err, started.Kill()); err != nil {
		return err
	}

	isMissing := func(word string) bool { return !strings.Contains(said, word) }
	if code == 0 || slices.ContainsFunc(says, isMissing) || strings.Contains(said, misplacedValue) {
		return fmt.Errorf("the program ended with the code %d, expected a refusal that says %q without the value: %s",
			code, says, started.Output.Excerpt())
	}

	return nil
}

func refusesEachCommand(ctx context.Context, own project) error {
	if err := own.succeeds(ctx, program.Migrate); err != nil {
		return err
	}

	own.settings["DELIVERY_ATTEMPTS"] = misplacedValue

	return checkEach(map[string]program.Command{
		"serve": program.Serve, "serve --with-worker": program.ServeWithWorker, "worker": program.Work,
		"migrate": program.Migrate, "jobs": program.ShowJobs, "feature": program.ShowFeatures,
		"backup": program.Backup, "backup --daily": program.BackupDaily, "restore": program.RestoreSQLite,
	}, func(command program.Command) error {
		return own.refusesWithoutTheValue(ctx, command, "DELIVERY_ATTEMPTS")
	})
}
