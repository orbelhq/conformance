package checks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/orbelhq/conformance/program"
)

func messageChannels() []Check {
	return []Check{
		{Says: "refuses to start in production when no company carries a channel, and says where to write it",
			Rules: []string{"B31", "B2"}, Step: 10, Run: onWitnessIn("notifications", refusesWithoutACompany)},
		{Says: "shows a message in the terminal of a developer when no company carries it",
			Rules: []string{"B35", "B2"}, Step: 10,
			Run: onWitnessIn("notifications", func(ctx context.Context, witness Witness) error {
				run := onSQLiteProject(startNotifier(onDeveloperMachine(), showsAMessage))

				return run(ctx, faultyWitness(witness, "no-company"))
			})},
		{Says: "refuses to start without the setting of a company, on the machine of a developer too",
			Rules: []string{"B2"}, Step: 10, Run: onWitnessIn("notifications", refusesWithoutACompanySetting)},
		{Says: "refuses to start with a wrong line of the channels, on the machine of a developer too",
			Rules: []string{"B31", "B38"}, Step: 10, Run: onWitnessIn("notifications", refusesWrongLines)},
		{Says: "refuses to start with a notification at a fixed time, on the machine of a developer too",
			Rules: []string{"F1"}, Step: 10, Run: onWitnessIn("notifications", refusesAScheduledNotification)},
	}
}

// startWithCompanies gives every setting that the companies need: only what the check looks for is wrong. No company is
// called.
func startWithCompanies(more program.Settings) program.Settings {
	settings := companySettings(slices.Repeat([]string{"127.0.0.1:9"}, len(companySettingNames())))
	maps.Copy(settings, more)

	return settings
}

func refusesWithoutACompany(ctx context.Context, witness Witness) error {
	refusal := startRefusal{settings: startWithCompanies(nil)}

	output, err := refusal.output(ctx, faultyWitness(witness, "no-company"))
	if err != nil {
		return err
	}

	return saysWhereToWriteTheCompany(output)
}

// saysWhereToWriteTheCompany wants one sentence with the file `Channels` and the call `sms(`. Each language has its own
// capital letters for them.
func saysWhereToWriteTheCompany(output string) error {
	return holdsSentenceWith(output, "channels", "sms(")
}

// holdsSentenceWith looks for one sentence with all these words, in small or capital letters.
func holdsSentenceWith(output string, words ...string) error {
	for line := range strings.Lines(output) {
		sentence := strings.ToLower(sentenceOf(line))
		if !slices.ContainsFunc(words, func(word string) bool { return !strings.Contains(sentence, word) }) {
			return nil
		}
	}

	return fmt.Errorf("no sentence holds the words %q: %.800s", words, output)
}

// sentenceOf leaves out the stack trace of a line of the logs. Another line is a sentence already.
func sentenceOf(line string) string {
	var written program.Line
	if json.Unmarshal([]byte(line), &written) != nil {
		return line
	}

	return fmt.Sprint(written["message"], " ", written["exception.message"])
}

func showsAMessage(ctx context.Context, server notifier) error {
	return server.whileRuns(ctx, program.Work, func(worker *program.Server) error {
		order, err := server.placeOrder(ctx, phoneNumber(anyCountry, 1))
		if err = errors.Join(err, server.ship(ctx, order)); err != nil {
			return err
		}

		return askUntilRight(ctx, func() error {
			if !strings.Contains(worker.Output.Text(), "Your order "+order+" left.") {
				return errors.New("the terminal of the worker does not show the message")
			}

			return server.showsNoJobOf(ctx, shippedNotification)
		})
	})
}

func refusesWithoutACompanySetting(ctx context.Context, witness Witness) error {
	return refusesInEachEnvironment(func(more program.Settings) error {
		settings := startWithCompanies(more)
		delete(settings, "ALPHA_SMS_URL")

		return startRefusal{settings, []string{"ALPHA_SMS_URL"}}.check(ctx, witness)
	})
}

func refusesInEachEnvironment(refuses func(program.Settings) error) error {
	return errors.Join(refuses(nil), refuses(onDeveloperMachine()))
}

func refusesWrongLines(ctx context.Context, witness Witness) error {
	folders := []string{
		"two-lines", "too-many-weights", "too-few-weights", "failover-and-weights", "failover-and-sticky",
		"sticky-and-weights", "prefix-on-last-line", "wrong-company",
	}

	return refusesEachFolder(ctx, witness, folders, startWithCompanies)
}

func refusesAScheduledNotification(ctx context.Context, witness Witness) error {
	return refusesEachFolder(ctx, witness, []string{"scheduled-notification"}, startWithCompanies)
}

// refusesEachFolder starts each of these faulty projects with its tables and with right settings: only the fault that
// its folder names is wrong.
func refusesEachFolder(
	ctx context.Context, witness Witness, folders []string, settingsWith func(program.Settings) program.Settings,
) error {
	var failures []error

	for _, folder := range folders {
		err := refusesInEachEnvironment(func(more program.Settings) error {
			refusal := startRefusal{settings: settingsWith(more)}

			return onSQLiteProject(refusesWithItsTables(refusal))(ctx, faultyWitness(witness, folder))
		})
		if err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", folder, err))
		}
	}

	return errors.Join(failures...)
}

// refusesWithItsTables lets `migrate` refuse the project too: the start must refuse it in any case.
func refusesWithItsTables(refusal startRefusal) func(context.Context, project) error {
	return func(ctx context.Context, own project) error {
		maps.Copy(own.settings, refusal.settings)

		if _, err := own.program.Run(ctx, own.settings, program.Migrate); err != nil {
			return err
		}

		return startRefusal{own.settings, refusal.says}.check(ctx, Witness{Program: own.program})
	}
}
