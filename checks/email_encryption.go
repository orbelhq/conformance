package checks

import (
	"context"
	"errors"
	"fmt"

	"github.com/orbelhq/conformance/smtp"
)

func refusesWrongCertificates(ctx context.Context, own project) error {
	trusted, err := smtp.NewAuthority()
	stranger, strangerErr := smtp.NewAuthority()

	if err = errors.Join(err, strangerErr); err != nil {
		return err
	}

	unknown, elsewhere := trustedMailService(trusted), trustedMailService(trusted)
	unknown.signedBy, elsewhere.certifiedHost = stranger, "mail.example.com"

	unknownLater, elsewhereLater := unknown, elsewhere
	unknownLater.scheme, elsewhereLater.scheme = startTLSScheme, startTLSScheme

	return checkEach(map[string]mailService{
		"signed by an unknown authority":                unknown,
		"for another server":                            elsewhere,
		"signed by an unknown authority, with STARTTLS": unknownLater,
		"for another server, with STARTTLS":             elsewhereLater,
	}, func(service mailService) error {
		return own.withMailServer(ctx, service, leavesAtOnce)
	})
}

// leavesAtOnce waits until the core reached the server: it must leave before it gives a password or an e-mail.
func leavesAtOnce(ctx context.Context, server serverWithMail) error {
	return server.whileWorkerRuns(ctx, func() error {
		err := errors.Join(server.invite(ctx, invitationTo(guestEmail)), askUntilRight(ctx, func() error {
			if server.mail.Connections() == 0 {
				return errors.New("the core did not reach the mail server")
			}

			return nil
		}), sleep(ctx, quietTime))

		return errors.Join(err, receivedNoCommand("a password or an e-mail", server.mail.Commands()))
	})
}

func receivedNoCommand(what string, count int) error {
	if count != 0 {
		return fmt.Errorf("the mail server received %d commands, such as %s; expected none", count, what)
	}

	return nil
}

func sendsNothingInClear(ctx context.Context, own project) error {
	mail, err := smtp.ListenInClear(ctx)
	if err != nil {
		return err
	}

	err = own.withServer(
		ctx, emailSettings(startTLSScheme, mail.Address()), func(ctx context.Context, server projectServer) error {
			return leavesAtOnce(ctx, serverWithMail{server, mail})
		},
	)

	return errors.Join(err, mail.Close())
}

func sendsNothingAfterARefusedStartTLS(ctx context.Context, own project) error {
	trusted, err := smtp.NewAuthority()
	if err != nil {
		return err
	}

	service := trustedMailService(trusted)
	service.scheme = startTLSScheme

	return own.withMailServer(ctx, service, func(ctx context.Context, server serverWithMail) error {
		server.mail.WillRefuseStartTLS()

		return leavesAtOnce(ctx, server)
	})
}

func encryptsBeforeThePassword(ctx context.Context, own project) error {
	return own.sendsThrough(ctx, startTLSScheme, "")
}

// sendsThrough sends an e-mail to a mail server that listens this way.
func (p project) sendsThrough(ctx context.Context, scheme, port string) error {
	trusted, err := smtp.NewAuthority()
	if err != nil {
		return err
	}

	service := trustedMailService(trusted)
	service.scheme, service.port = scheme, port

	err = p.withMailServer(ctx, service, func(ctx context.Context, server serverWithMail) error {
		return server.whileWorkerRuns(ctx, func() error {
			inviteErr := server.invite(ctx, invitationTo(guestEmail))
			_, triesErr := server.waitForTries(ctx, 1, guestEmail)

			return errors.Join(inviteErr, triesErr, receivedNoCommand("a password in clear", server.mail.CommandsInClear()))
		})
	})
	if err != nil {
		return fmt.Errorf("with %s: %w", scheme, err)
	}

	return nil
}
