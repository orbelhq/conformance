package checks

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/orbelhq/conformance/program"
	"github.com/orbelhq/conformance/smtp"
)

func emailPrivacy() []Check {
	return []Check{
		{Says: "refuses to start in production without a mail server, or without a sender",
			Rules: []string{"B2"}, Step: 10, Run: onWitnessIn("emails", refusesWithoutAMailServer)},
		{Says: "shows an e-mail in the terminal of a developer who has no mail server",
			Rules: []string{"B2", "B35"}, Step: 10, Run: onEmailProject(showsAnEmail)},
	}
}

// hidesTheEmails refuses each e-mail once: the server then repeats the address, as many do.
func hidesTheEmails(ctx context.Context, server serverWithMail) error {
	server.mail.WillAnswer(
		smtp.Answer{Recipient: refusesForNow}, smtp.Answer{Recipient: accepts, Message: accepts},
		smtp.Answer{Recipient: refusesForGood},
	)

	return server.whileRuns(ctx, program.Work, func(worker *program.Server) error {
		err := server.invite(ctx, invitationTo(guestEmail))
		_, triesErr := server.waitForTries(ctx, 2, guestEmail)
		err = errors.Join(err, triesErr, server.invite(ctx, invitationTo(guestEmail)))
		_, triesErr = server.waitForTries(ctx, 3, guestEmail)

		if err = errors.Join(err, triesErr, sleep(ctx, quietTime)); err != nil {
			return err
		}

		name, _, _ := strings.Cut(guestEmail, "@")
		sentence, _, _ := strings.Cut(invitationText, " à")

		for _, hidden := range []string{name, sentence, smtp.Password, url.QueryEscape(smtp.Password)} {
			if logs := server.process.Output.Text() + worker.Output.Text(); strings.Contains(logs, hidden) {
				return fmt.Errorf("the logs hold %q: %.1600s", hidden, logs)
			}
		}

		return nil
	})
}

func refusesWithoutAMailServer(ctx context.Context, witness Witness) error {
	var failures []error

	for _, name := range []string{"EMAIL_URL", "EMAIL_FROM"} {
		settings := emailSettings(smtpsScheme, "127.0.0.1:9")
		delete(settings, name)

		failures = append(failures, startRefusal{settings, []string{name}}.check(ctx, witness))
	}

	return errors.Join(failures...)
}

func showsAnEmail(ctx context.Context, own project) error {
	return own.withServer(ctx, onDeveloperMachine(), func(ctx context.Context, server projectServer) error {
		return server.whileRuns(ctx, program.Work, func(worker *program.Server) error {
			sent := invitationTo(guestEmail)
			sent.text = "Dinner is ready"

			return errors.Join(server.invite(ctx, sent), askUntilRight(ctx, func() error {
				if !strings.Contains(worker.Output.Text(), sent.text) {
					return errors.New("the terminal of the worker does not show the e-mail")
				}

				return nil
			}))
		})
	})
}
