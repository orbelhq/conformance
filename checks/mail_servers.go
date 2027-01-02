package checks

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/orbelhq/conformance/smtp"
)

func mailServers() []Check {
	return []Check{
		{Says: "tries an e-mail again when the mail server refuses the password, until it takes it",
			Rules: []string{"B12", "F9"}, Step: 10, Limit: 5 * time.Minute, Run: onEmailServer(waitsForTheRightPassword)},
		{Says: "sends nothing to a mail server whose certificate is wrong",
			Rules: []string{"B12"}, Step: 10, Run: onEmailProject(refusesWrongCertificates)},
		{Says: "sends nothing to a mail server that cannot encrypt",
			Rules: []string{"B12"}, Step: 10, Run: onEmailProject(sendsNothingInClear)},
		{Says: "sends nothing to a mail server that refuses to encrypt",
			Rules: []string{"B12"}, Step: 10, Run: onEmailProject(sendsNothingAfterARefusedStartTLS)},
		{Says: "asks a mail server to encrypt before it gives the password, when its address begins with smtp",
			Rules: []string{"B12"}, Step: 10, Run: onEmailProject(encryptsBeforeThePassword)},
		{Says: "sends an e-mail to the usual port when the address of the mail server has none",
			Rules: []string{"B12"}, Step: 10, Run: onEmailProject(usesTheUsualPorts)},
		{Says: "writes the name of the shop beside its address in an e-mail",
			Rules: []string{"B12"}, Step: 10, Run: onEmailProject(writesTheNameOfTheShop)},
		{Says: "refuses to start with a wrong address of the mail server or of the sender",
			Rules: []string{"B12", "B13", "P2", "P3"}, Step: 10, Run: onWitnessIn("emails", refusesWrongEmailSettings)},
	}
}

// waitsForTheRightPassword plays a password that changed at the provider, with each status that says so. For each one,
// a new worker has no open connection.
func waitsForTheRightPassword(ctx context.Context, server serverWithMail) error {
	for _, status := range []int{530, 534, 535, 538} {
		server.mail.WillRefuseSignIns(status)

		err := server.whileWorkerRuns(ctx, func() error {
			return server.waitsWhileSignInsFail(ctx, fmt.Sprintf("guest%d@example.com", status))
		})
		if err != nil {
			return fmt.Errorf("when the mail server refuses the password with %d: %w", status, err)
		}
	}

	return nil
}

func (s serverWithMail) waitsWhileSignInsFail(ctx context.Context, email string) error {
	err := errors.Join(s.invite(ctx, invitationTo(email)), askUntilRight(ctx, func() error {
		if s.mail.RefusedSignIns() == 0 {
			return errors.New("the core did not give the password")
		}

		return nil
	}), sleep(ctx, quietTime))

	s.mail.WillTakeSignIns()

	_, triesErr := s.waitForTries(ctx, 1, email)

	return errors.Join(err, triesErr)
}

// usesTheUsualPorts opens the ports that RFC 8314 and RFC 6409 give to a mail server.
func usesTheUsualPorts(ctx context.Context, own project) error {
	return errors.Join(own.sendsThrough(ctx, smtpsScheme, "465"), own.sendsThrough(ctx, startTLSScheme, "587"))
}

func writesTheNameOfTheShop(ctx context.Context, own project) error {
	const name = "Épicerie de Grâce"

	trusted, err := smtp.NewAuthority()
	if err != nil {
		return err
	}

	service := trustedMailService(trusted)
	service.sender = name + " <" + shopEmail + ">"

	return own.withMailServer(ctx, service, func(ctx context.Context, server serverWithMail) error {
		return server.whileWorkerRuns(ctx, func() error {
			err := server.invite(ctx, invitationTo(guestEmail))
			tries, triesErr := server.waitForTries(ctx, 1, guestEmail)

			if err = errors.Join(err, triesErr); err != nil {
				return err
			}

			sent, err := tries[0].Read()
			if err == nil && sent.SenderName != name {
				err = fmt.Errorf("the name of the sender is %q, expected %q", sent.SenderName, name)
			}

			return errors.Join(err, invitationTo(guestEmail).isWrittenIn(tries[0]))
		})
	})
}

func refusesWrongEmailSettings(ctx context.Context, witness Witness) error {
	const password = "s3cret-of-a-wrong-address"

	var refusals []startRefusal

	for _, address := range []string{
		"https://shop:" + password + "@127.0.0.1:9", "shop:" + password + "@127.0.0.1:9", "smtps://", misplacedValue,
	} {
		refusals = append(refusals, refusalOfEmailSetting("EMAIL_URL", address))
	}

	for _, sender := range []string{
		misplacedValue, "Ma Boutique", "Ma Boutique <shop>",
		"Ma Boutique <shop@example.com", "shop@example.com, other@example.com",
		"shop@example.com\r\nBcc: eve@example.com", "Ma Boutique\r\nBcc: eve@example.com <shop@example.com>",
		"Ma Boutique\nBcc: eve@example.com <shop@example.com>",
	} {
		refusals = append(refusals, refusalOfEmailSetting("EMAIL_FROM", sender))
	}

	var failures []error

	for _, refusal := range refusals {
		output, err := refusal.output(ctx, witness)
		if strings.Contains(output, password) {
			err = errors.Join(err, errors.New("the refusal shows the password of the mail server"))
		}

		if err != nil {
			failures = append(failures, fmt.Errorf("with %v: %w", refusal.settings, err))
		}
	}

	return errors.Join(failures...)
}

// refusalOfEmailSetting gives one wrong value beside right ones. The refusal names the setting.
func refusalOfEmailSetting(name, value string) startRefusal {
	settings := emailSettings(smtpsScheme, "127.0.0.1:9")
	settings[name] = value

	return startRefusal{settings, []string{name}}
}
