package checks

import (
	"context"
	"errors"
	"maps"
	"net/http"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

func pushCompanies() []Check {
	return []Check{
		{Says: "sends a push by the company of each device",
			Rules: []string{"B32", "B33"}, Step: 10,
			Run: onWitnessIn("push/two-companies", onSQLiteProject(withPushServer(nil, sendsByTheCompanyOfEachDevice)))},
		{Says: "refuses a device without its company when there are several, and an unknown company",
			Rules: []string{"B33"}, Step: 10,
			Run: onWitnessIn("push/two-companies", onSQLiteProject(withPushServer(nil, asksForTheCompany)))},
		{Says: "takes the name of its only company, and refuses another one",
			Rules: []string{"B33"}, Step: 10, Run: onPushServer(knowsItsOnlyCompany)},
		{Says: "refuses to start with a wrong line for the pushes, on the machine of a developer too",
			Rules: []string{"B31", "B38"}, Step: 10, Run: onPushWitness(refusesWrongPushLines)},
		{Says: "refuses to start in production when no company carries the pushes, and says where to write it",
			Rules: []string{"B31"}, Step: 10, Run: onPushWitness(refusesWithoutACompanyOfPushes)},
		{Says: "refuses to start without the table of the devices, and says what to run",
			Rules: []string{"K18"}, Step: 10, Run: onPushWitness(refusesWithoutMigrationOf(
				"push_devices", startRefusal{startWithPushCompanies(nil), []string{"orbel add push"}},
			))},
	}
}

func (u user) sendDeviceOf(ctx context.Context, company, deviceID string) api.Answer {
	return u.sendDevice(ctx, field("deviceId", deviceID)+","+field("provider", company))
}

func sendsByTheCompanyOfEachDevice(ctx context.Context, server pushServer, member user) error {
	other, err := member.openSession(ctx)
	err = errors.Join(
		err, member.sendDeviceOf(ctx, "alpha", "phone").Is(http.StatusNoContent),
		other.sendDeviceOf(ctx, "beta", "tablet").Is(http.StatusNoContent),
		server.reachesOnly(ctx, member, "phone", "tablet"), server.reachesOnly(ctx, member, "phone", "tablet"),
	)

	for number, deviceID := range []string{"phone", "tablet"} {
		sent, readErr := messagesOf(number, server.companies[number])
		err = errors.Join(err, readErr, wentToEach(sent, []string{deviceID, deviceID}))
	}

	return err
}

func asksForTheCompany(ctx context.Context, server pushServer, member user) error {
	return errors.Join(
		member.sendDevice(ctx, field("deviceId", "phone")).Blames("provider: required"),
		member.sendDeviceOf(ctx, "gamma", "phone").Blames("provider: unknown_choice"),
		member.sendDeviceOf(ctx, "AlphaPush", "phone").Blames("provider: unknown_choice"),
		member.sendDeviceOf(ctx, "beta", "phone").Is(http.StatusNoContent),
		server.reachesOnly(ctx, member, "phone"),
	)
}

func knowsItsOnlyCompany(ctx context.Context, server pushServer, member user) error {
	return errors.Join(
		member.sendDeviceOf(ctx, "beta", "phone").Blames("provider: unknown_choice"),
		member.sendDeviceOf(ctx, "alpha", "phone").Is(http.StatusNoContent),
		server.reachesOnly(ctx, member, "phone"),
	)
}

// startWithPushCompanies gives every setting that the companies need. No company is called.
func startWithPushCompanies(more program.Settings) program.Settings {
	settings := pushSettings([]string{"127.0.0.1:9", "127.0.0.1:9"})
	settings["ALPHA_SMS_URL"] = settings["ALPHA_PUSH_URL"]
	settings["ENCRYPTION_KEY"] = encryptionKey("a")

	maps.Copy(settings, more)

	return settings
}

func refusesWithoutACompanyOfPushes(ctx context.Context, witness Witness) error {
	refusal := startRefusal{settings: startWithPushCompanies(nil)}

	output, err := refusal.output(ctx, faultyWitness(witness, "no-company"))
	if err != nil {
		return err
	}

	return holdsSentenceWith(output, "channels", "push(")
}

func refusesWrongPushLines(ctx context.Context, witness Witness) error {
	folders := []string{"failover", "weights", "sticky", "for-prefix", "wrong-company"}

	return refusesEachFolder(ctx, witness, folders, startWithPushCompanies)
}
