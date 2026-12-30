package checks

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/orbelhq/conformance/program"
	"github.com/orbelhq/conformance/smtp"
)

func emailPrivacy() []Check {
	return []Check{
		{Says: "sends nothing to a mail server whose certificate is wrong",
			Rules: []string{"B12"}, Step: 10, Run: onEmailProject(refusesWrongCertificates)},
		{Says: "sends nothing to a mail server that cannot encrypt",
			Rules: []string{"B12"}, Step: 10, Run: onEmailProject(sendsNothingInClear)},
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

		for _, hidden := range []string{name, sentence, smtp.Password} {
			if logs := server.process.Output.Text() + worker.Output.Text(); strings.Contains(logs, hidden) {
				return fmt.Errorf("the logs hold %q: %.1600s", hidden, logs)
			}
		}

		return nil
	})
}

func refusesWrongCertificates(ctx context.Context, own project) error {
	trusted, err := smtp.NewAuthority()
	stranger, strangerErr := smtp.NewAuthority()

	if err = errors.Join(err, strangerErr); err != nil {
		return err
	}

	unknown, elsewhere := trustedMail(trusted), trustedMail(trusted)
	unknown.signedBy, elsewhere.host = stranger, "mail.example.com"

	return checkEach(map[string]mailCertificate{
		"signed by an unknown authority": unknown,
		"for another server":             elsewhere,
	}, func(shown mailCertificate) error {
		return own.withMailServer(ctx, shown, leavesAtOnce)
	})
}

// leavesAtOnce waits until the core reached the server: it must leave before it asks for anything.
func leavesAtOnce(ctx context.Context, server serverWithMail) error {
	return server.whileWorkerRuns(ctx, func() error {
		err := errors.Join(server.invite(ctx, invitationTo(guestEmail)), askUntilRight(ctx, func() error {
			if server.mail.Connections() == 0 {
				return errors.New("the core did not reach the mail server")
			}

			return nil
		}), sleep(ctx, quietTime))

		return errors.Join(err, receivedNothing(server.mail))
	})
}

func receivedNothing(mail *smtp.Server) error {
	if commands := mail.Commands(); commands != 0 {
		return fmt.Errorf("the mail server received %d commands, such as a password or an e-mail; expected none", commands)
	}

	return nil
}

// sendsNothingInClear accepts a core that refuses this address at the start.
func sendsNothingInClear(ctx context.Context, own project) error {
	mail, err := smtp.ListenInClear(ctx)
	if err != nil {
		return err
	}

	settings := emailSettings("smtp", mail.Address())

	refusal := startRefusal{settings, []string{"EMAIL_URL"}}
	if refusal.check(ctx, Witness{Program: own.program}) == nil {
		return mail.Close()
	}

	err = own.withServer(ctx, settings, func(ctx context.Context, server projectServer) error {
		return server.whileWorkerRuns(ctx, func() error {
			return errors.Join(server.invite(ctx, invitationTo(guestEmail)), sleep(ctx, timeForNewTries))
		})
	})

	return errors.Join(err, receivedNothing(mail), mail.Close())
}

func refusesWithoutAMailServer(ctx context.Context, witness Witness) error {
	var failures []error

	for _, name := range []string{"EMAIL_URL", "EMAIL_FROM"} {
		settings := emailSettings("smtps", "127.0.0.1:9")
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
