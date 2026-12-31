package checks

import (
	"context"
	"errors"
	"fmt"

	"github.com/orbelhq/conformance/program"
	"github.com/orbelhq/conformance/smtp"
)

const (
	accepts = 250
	// refusesForNow and refusesForGood are what a mail server often answers when it does not take an e-mail.
	refusesForNow  = 451
	refusesForGood = 550
)

func emails() []Check {
	return []Check{
		{Says: "sends an e-mail as the project wrote it, in a job",
			Rules: []string{"B12", "B11"}, Step: 10, Run: onEmailServer(sendsAnEmail)},
		{Says: "tries an e-mail again when the server refuses it for now or says nothing, with the same Message-ID",
			Rules: []string{"B12", "B13", "F7"}, Step: 10, Run: onEmailServer(triesAnEmailAgain)},
		{Says: "sets aside at once an e-mail that the server refuses for good",
			Rules: []string{"B12", "F10"}, Step: 10, Run: onEmailServer(setsARefusedEmailAside)},
		{Says: "refuses a line break in the address and in the subject of an e-mail",
			Rules: []string{"B13"}, Step: 10, Run: onEmailServer(refusesLineBreaks)},
		{Says: "keeps the address and the text of an e-mail out of the logs",
			Rules: []string{"B13", "B29"}, Step: 10, Run: onEmailServer(hidesTheEmails)},
	}
}

func sendsAnEmail(ctx context.Context, server serverWithMail) error {
	expected := invitationTo(guestEmail)

	err := errors.Join(server.invite(ctx, expected), sleep(ctx, quietTime))
	if tries := server.mail.Tries(); err != nil || len(tries) != 0 {
		return errors.Join(err, checkCount("before the worker starts", len(tries), 0))
	}

	return server.whileWorkerRuns(ctx, func() error {
		tries, err := server.waitForTries(ctx, 1, guestEmail)
		if err = errors.Join(err, sleep(ctx, quietTime)); err != nil {
			return err
		}

		return errors.Join(
			checkCount("for one invitation", len(server.mail.Tries()), 1), expected.isWrittenIn(tries[0]),
		)
	})
}

func checkCount(moment string, count, expected int) error {
	if count != expected {
		return fmt.Errorf("the mail server received %d e-mails %s, expected %d", count, moment, expected)
	}

	return nil
}

func (i invitation) isWrittenIn(sent smtp.Try) error {
	message, err := sent.Read()
	if err != nil {
		return err
	}

	expected := smtp.Message{
		ID: message.ID, SenderName: message.SenderName, From: shopEmail, To: i.email, Subject: i.subject, Text: i.text,
	}
	if message.ID == "" || message != expected || sent.Sender != shopEmail {
		return fmt.Errorf("the e-mail of %s is %q, expected %q with a Message-ID", sent.Sender, message, expected)
	}

	return nil
}

func triesAnEmailAgain(ctx context.Context, server serverWithMail) error {
	first, second := "ada@example.com", "grace@example.com"

	return server.whileWorkerRuns(ctx, func() error {
		err := errors.Join(
			server.isTriedAgain(ctx, guestEmail, smtp.Answer{Recipient: refusesForNow}),
			server.isTriedAgain(ctx, first, smtp.Answer{Recipient: accepts, Message: refusesForNow}),
			server.isTriedAgain(ctx, second, smtp.Answer{Recipient: accepts, Message: smtp.LostAnswer}),
		)
		if err != nil {
			return err
		}

		return server.keepOneID(first, second)
	})
}

// isTriedAgain gives this answer to the first try only.
func (s serverWithMail) isTriedAgain(ctx context.Context, email string, answer smtp.Answer) error {
	s.mail.WillAnswer(answer, smtp.Answer{Recipient: accepts, Message: accepts})

	err := s.invite(ctx, invitationTo(email))
	_, triesErr := s.waitForTries(ctx, 2, email)

	return errors.Join(err, triesErr, sleep(ctx, quietTime), checkCount("for "+email, len(s.triesFor(email)), 2))
}

// keepOneID wants the same Message-ID in the two tries of an e-mail, and another one in each e-mail.
func (s serverWithMail) keepOneID(emails ...string) error {
	known := map[string]bool{}

	for _, email := range emails {
		tries := s.triesFor(email)
		first, err := tries[0].Read()
		second, readErr := tries[1].Read()

		if err = errors.Join(err, readErr); err != nil {
			return err
		}

		if first.ID != second.ID || known[first.ID] {
			return fmt.Errorf("the Message-ID is %q, then %q; the other e-mails have %v", first.ID, second.ID, known)
		}

		known[first.ID] = true
	}

	return nil
}

// setsARefusedEmailAside refuses the address of the first e-mail, and the text of the second one.
func setsARefusedEmailAside(ctx context.Context, server serverWithMail) error {
	server.mail.WillAnswer(
		smtp.Answer{Recipient: refusesForGood}, smtp.Answer{Recipient: accepts, Message: refusesForGood},
	)

	return server.whileWorkerRuns(ctx, func() error {
		err := server.invite(ctx, invitationTo(guestEmail), invitationTo(guestEmail))
		_, triesErr := server.waitForTries(ctx, 2, guestEmail)

		err = errors.Join(
			err, triesErr, sleep(ctx, timeForNewTries), server.showsJobsOf(ctx, invitationNotification),
			checkCount("after two refusals", len(server.mail.Tries()), 2),
		)
		if err != nil {
			return err
		}

		server.mail.WillAccept()

		err = server.succeeds(ctx, program.RetryJobs)
		_, triesErr = server.waitForTries(ctx, 4, guestEmail)

		return errors.Join(err, triesErr)
	})
}

// refusesLineBreaks sends a right e-mail last: it shows that the worker does its jobs.
func refusesLineBreaks(ctx context.Context, server serverWithMail) error {
	const header = "Bcc: eve@example.com"

	var wrong []invitation
	for _, lineBreak := range []string{"\r\n", "\n", "\r"} {
		inSubject, inAddress := invitationTo(guestEmail), invitationTo(guestEmail+lineBreak+header)
		inSubject.subject += lineBreak + header
		wrong = append(wrong, inSubject, inAddress)
	}

	return server.whileWorkerRuns(ctx, func() error {
		const last = "grace@example.com"

		err := errors.Join(server.invite(ctx, wrong...), server.invite(ctx, invitationTo(last)))
		_, triesErr := server.waitForTries(ctx, 1, last)

		return errors.Join(
			err, triesErr, sleep(ctx, quietTime), checkCount("besides the right one", len(server.mail.Tries())-1, 0),
			server.showsJobsOf(ctx, invitationNotification),
		)
	})
}
