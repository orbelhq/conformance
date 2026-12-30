package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/program"
	"github.com/orbelhq/conformance/smtp"
)

func codeSecrets() []Check {
	return []Check{
		{Says: "stores neither a code nor its SHA-256",
			Rules: []string{"J25"}, Step: 11, Run: onAuthServer(nil, storesNoCode)},
		{Says: "records an event that holds neither the email nor the code",
			Rules: []string{"J25"}, Step: 11, Run: onAuthWitness(onPostgreSQLProject(recordsNoEmailAndNoCode))},
		{Says: "sends the same code when it sends an e-mail again",
			Rules: []string{"J25"}, Step: 11, Run: onAuthServer(nil, sendsTheSameCodeAgain)},
		{Says: "writes the name of the service and the 10 minutes in the e-mail of a code",
			Rules: []string{"J34"}, Step: 11, Run: onAuthServer(nil, namesTheServiceAndTheDuration)},
		{Says: "writes no code in its logs",
			Rules: []string{"J34"}, Step: 11, Run: onAuthWitness(onSQLiteProject(
				withAuthServer(program.Settings{"LOG_LEVEL": "debug"}, hidesTheCodes),
			))},
	}
}

func storesNoCode(ctx context.Context, server authServer) error {
	code, err := server.receiveCode(ctx, otps)
	if err != nil {
		return err
	}

	return server.doesNotStore(code)
}

func (s authServer) doesNotStore(code receivedCode) error {
	stored, err := s.databaseContent()
	if err != nil {
		return err
	}

	// There are few codes of 8 digits: their hash alone gives them.
	if strings.Contains(stored, code.digits) || holdsHashOf(stored, code.digits) == nil {
		return errors.New("the database holds the code, or its SHA-256")
	}

	return nil
}

// recordsNoEmailAndNoCode reads the table of the jobs before the worker starts.
func recordsNoEmailAndNoCode(ctx context.Context, own project, database *databases.Database) error {
	return withAuthServer(nil, func(ctx context.Context, server authServer) error {
		err := server.askForCode(ctx, otps, memberEmail).Is(http.StatusAccepted)
		jobs, readErr := jobsIn(ctx, database)

		if err = errors.Join(err, readErr); err != nil {
			return err
		}

		return server.whileWorkerRuns(ctx, func() error {
			tries, err := server.waitForTries(ctx, 1, memberEmail)
			if err != nil {
				return err
			}

			digits, err := codeIn(tries[0])
			if err == nil && (strings.Contains(jobs, memberEmail) || strings.Contains(jobs, digits)) {
				err = fmt.Errorf("the table of the jobs holds the email or the code: %.800s", jobs)
			}

			return err
		})
	})(ctx, own)
}

// jobsIn gives the table of the jobs, which must hold one: without it, no message can leave.
func jobsIn(ctx context.Context, database *databases.Database) (string, error) {
	jobs, err := database.Run(ctx, "SELECT CAST(background_jobs AS text) FROM background_jobs")
	if err == nil && strings.TrimSpace(jobs) == "" {
		err = errors.New("the table of the jobs is empty: no message can leave")
	}

	return jobs, err
}

func sendsTheSameCodeAgain(ctx context.Context, server authServer) error {
	server.mail.WillAnswer(
		smtp.Answer{Recipient: accepts, Message: refusesForNow}, smtp.Answer{Recipient: accepts, Message: accepts},
	)

	code, err := server.receiveCode(ctx, otps)
	if err != nil {
		return err
	}

	tries, err := server.waitForTries(ctx, 2, memberEmail)
	if err != nil {
		return err
	}

	again, err := codeIn(tries[1])
	if err == nil && again != code.digits {
		err = fmt.Errorf("the first e-mail holds the code %s, and the second one %s", code.digits, again)
	}

	err = errors.Join(err, server.signInWith(ctx, code).Is(http.StatusCreated))

	other, otherErr := server.receiveCode(ctx, otps)
	if other.digits == code.digits {
		otherErr = errors.Join(otherErr, errors.New("another request has the same code"))
	}

	return errors.Join(err, otherErr)
}

func namesTheServiceAndTheDuration(ctx context.Context, server authServer) error {
	return onEachRequestOfCode(func(path string) error {
		received := len(server.triesFor(memberEmail))

		err := server.askForCode(ctx, path, memberEmail).Is(http.StatusAccepted)
		tries, triesErr := server.waitForTries(ctx, received+1, memberEmail)

		if err = errors.Join(err, triesErr); err != nil {
			return err
		}

		message, err := tries[received].Read()

		return errors.Join(err, saysTheServiceAndTheDuration(message.Text))
	})
}

func saysTheServiceAndTheDuration(text string) error {
	if !strings.Contains(text, nameOfService) || !regexp.MustCompile(`\b10\b`).MatchString(text) {
		return fmt.Errorf("the message does not say %s and 10 minutes: %q", nameOfService, text)
	}

	return nil
}

// hidesTheCodes also makes the core write what it does when an e-mail is refused, and when a code is.
func hidesTheCodes(ctx context.Context, server authServer) error {
	server.mail.WillAnswer(
		smtp.Answer{Recipient: accepts, Message: refusesForNow}, smtp.Answer{Recipient: accepts, Message: accepts},
	)

	return server.whileRuns(ctx, program.Work, func(worker *program.Server) error {
		code, err := server.receiveCode(ctx, otps)
		_, triesErr := server.waitForTries(ctx, 2, memberEmail)

		if err = errors.Join(err, triesErr); err != nil {
			return err
		}

		wrong := code.wrong()
		refused, accepted := server.signInWith(ctx, wrong), server.signInWith(ctx, code)
		err = errors.Join(isWrongCode(refused), accepted.Is(http.StatusCreated), sleep(ctx, quietTime))
		_, linesErr := server.process.Output.WaitForRequestLines(ctx, accepted.RequestID)

		return errors.Join(err, linesErr, checkEach(map[string]string{
			"the server": server.process.Output.Text(), "the worker": worker.Output.Text(),
		}, func(logs string) error {
			if strings.Contains(logs, code.digits) || strings.Contains(logs, wrong.digits) {
				return fmt.Errorf("the logs hold the code %s or %s: %.1600s", code.digits, wrong.digits, logs)
			}

			return nil
		}))
	})
}
