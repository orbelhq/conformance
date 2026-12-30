package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/program"
)

func smsSecrets() []Check {
	return []Check{
		{Says: "stores neither the code of an SMS nor its SHA-256",
			Rules: []string{"J25"}, Step: 11, Run: onSMSServer(storesNoCodeOfAnSMS)},
		{Says: "records an event that holds neither the phone nor the code",
			Rules: []string{"J25", "B29"}, Step: 11, Run: onSMSWitness(onPostgreSQLProject(recordsNoPhoneAndNoCode))},
		{Says: "names the service and the duration in the SMS of a code",
			Rules: []string{"J34"}, Step: 11, Run: onSMSServer(saysWhatAnSMSIsFor)},
		{Says: "writes no phone and no code of an SMS in the logs",
			Rules: []string{"J34", "B29"}, Step: 11, Run: onSMSWitness(onSQLiteProject(
				withSMSServer(program.Settings{"LOG_LEVEL": "debug"}, hidesPhonesAndTheirCodes),
			))},
	}
}

func storesNoCodeOfAnSMS(ctx context.Context, server smsServer) error {
	_, code, err := server.receiveNewPhoneCode(ctx, server.member(), ivorianPhone)
	if err != nil {
		return err
	}

	return server.doesNotStore(code)
}

// recordsNoPhoneAndNoCode reads the table of the jobs before the worker starts.
func recordsNoPhoneAndNoCode(ctx context.Context, own project, database *databases.Database) error {
	return withSMSServer(nil, func(ctx context.Context, server smsServer) error {
		member, err := server.member().openSession(ctx)
		if err != nil {
			return err
		}

		err = member.askForNewPhone(ctx, ivorianPhone).Is(http.StatusAccepted)
		jobs, readErr := jobsIn(ctx, database)

		if err = errors.Join(err, readErr); err != nil {
			return err
		}

		return server.whileWorkerRuns(ctx, func() error {
			messages, err := server.waitForSMS(ctx, 1, ivorianPhone)
			if err != nil {
				return err
			}

			digits, err := onlyCodeIn(messages[0].Text)
			if err != nil {
				return err
			}

			return hidesEach("the table of the jobs", jobs, ivorianPhone, digits)
		})
	})(ctx, own)
}

func saysWhatAnSMSIsFor(ctx context.Context, server smsServer) error {
	err := server.givePhone(ctx, server.member(), ivorianPhone)
	_, codeErr := server.receiveSignInSMS(ctx, ivorianPhone)
	messages, readErr := server.smsTo(ivorianPhone)

	if err = errors.Join(err, codeErr, readErr); err != nil {
		return err
	}

	for _, message := range messages {
		err = errors.Join(err, saysTheServiceAndTheDuration(message.Text))
	}

	return err
}

// hidesPhonesAndTheirCodes also makes the company refuse an SMS, and the core refuse some requests.
func hidesPhonesAndTheirCodes(ctx context.Context, server smsServer) error {
	server.company.willAnswerStatuses(http.StatusServiceUnavailable, http.StatusOK)

	return server.whileRuns(ctx, program.Work, func(worker *program.Server) error {
		member, code, err := server.receiveNewPhoneCode(ctx, server.member(), ivorianPhone)
		if err != nil {
			return err
		}

		answers := []api.Answer{
			server.askForSMS(ctx, "+12015550123"), server.askForSMS(ctx, "0707070707"), server.askForSMS(ctx, canadianPhone),
			member.confirmPhone(ctx, code.wrong()), member.confirmPhone(ctx, code),
		}
		for _, answer := range answers {
			_, linesErr := server.process.Output.WaitForRequestLines(ctx, answer.RequestID)
			err = errors.Join(err, linesErr)
		}

		return errors.Join(
			err, answers[len(answers)-1].Is(http.StatusNoContent), sleep(ctx, quietTime),
			hidesEach("the logs", server.process.Output.Text()+worker.Output.Text(),
				ivorianPhone, canadianPhone, "+12015550123", "0707070707", code.digits, code.wrong().digits),
		)
	})
}

// hidesEach looks for the phones without their plus sign, which can be written in another way.
func hidesEach(place, content string, secrets ...string) error {
	for _, secret := range secrets {
		if strings.Contains(content, strings.TrimPrefix(secret, "+")) {
			return fmt.Errorf("%s: %s can be read: %.1600s", place, secret, content)
		}
	}

	return nil
}
