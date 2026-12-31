package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"

	"github.com/orbelhq/conformance/program"
	"github.com/orbelhq/conformance/smtp"
)

const (
	shopEmail       = "shop@example.com"
	guestEmail      = "ada.of.the.guests@example.com"
	invitationText  = "Une place vous attend à table.\n.\nÀ demain"
	invitationTitle = "Votre invitation est arrivée"

	invitationNotification = "InvitationNotification"

	// smtpsScheme encrypts from the first byte. With startTLSScheme, the program asks the server to encrypt.
	smtpsScheme    = "smtps"
	startTLSScheme = "smtp"
)

// invitation is what the witness writes to a guest.
type invitation struct{ email, subject, text string }

func invitationTo(email string) invitation {
	return invitation{email: email, subject: invitationTitle, text: invitationText}
}

// serverWithMail is a running server of a project, with the server that takes its e-mails.
type serverWithMail struct {
	projectServer

	mail *smtp.Server
}

// onEmailServer gives a witness that trusts the authority of its mail server.
func onEmailServer(run func(context.Context, serverWithMail) error) func(context.Context, Witness) error {
	return onEmailProject(func(ctx context.Context, own project) error {
		trusted, err := smtp.NewAuthority()
		if err != nil {
			return err
		}

		return own.withMailServer(ctx, trustedMailService(trusted), run)
	})
}

func onEmailProject(run func(context.Context, project) error) func(context.Context, Witness) error {
	return onWitnessIn("emails", onSQLiteProject(run))
}

// mailService is how a mail server listens, and the certificate that it shows.
type mailService struct {
	mailCertificate

	scheme string
	// port is the usual port, which EMAIL_URL leaves out. When it is empty, the server takes a free port, and EMAIL_URL
	// names it.
	port string
	// sender is what EMAIL_FROM holds.
	sender string
}

// mailCertificate is the certificate of a mail server, and the only authority that the witness trusts.
type mailCertificate struct {
	trusted, signedBy smtp.Authority
	certifiedHost     string
}

func trustedMailService(authority smtp.Authority) mailService {
	return mailService{
		mailCertificate: mailCertificate{trusted: authority, signedBy: authority, certifiedHost: "127.0.0.1"},
		scheme:          smtpsScheme, sender: shopEmail,
	}
}

// listen also gives the address to write in EMAIL_URL.
func (m mailService) listen(ctx context.Context) (server *smtp.Server, host string, err error) {
	certificate, err := m.signedBy.CertificateFor(m.certifiedHost)
	if err != nil {
		return nil, "", err
	}

	start := smtp.Listen
	if m.scheme == startTLSScheme {
		start = smtp.ListenWithStartTLS
	}

	if m.port != "" {
		server, err = start(ctx, "127.0.0.1:"+m.port, certificate)

		return server, "127.0.0.1", err
	}

	server, err = start(ctx, smtp.AnyFreeAddress, certificate)
	if err != nil {
		return nil, "", err
	}

	return server, server.Address(), nil
}

func (p project) withMailServer(
	ctx context.Context, service mailService, run func(context.Context, serverWithMail) error,
) error {
	mail, host, err := service.listen(ctx)
	if err != nil {
		return err
	}

	authority := filepath.Join(p.program.Directory, "authority.pem")
	if err = os.WriteFile(authority, service.trusted.PEM(), 0o600); err != nil {
		return errors.Join(err, mail.Close())
	}

	settings := emailSettings(service.scheme, host)
	settings["EMAIL_FROM"], settings["SSL_CERT_FILE"] = service.sender, authority
	settings[privateHostsSetting] = withPrivateHost(p.settings, mail.Address())[privateHostsSetting]

	err = p.withServer(ctx, settings, func(ctx context.Context, server projectServer) error {
		return run(ctx, serverWithMail{server, mail})
	})

	return errors.Join(err, mail.Close())
}

func emailSettings(scheme, host string) program.Settings {
	address := url.URL{Scheme: scheme, User: url.UserPassword(smtp.User, smtp.Password), Host: host}

	settings := privateHosts(host)
	settings["EMAIL_URL"] = address.String()
	settings["EMAIL_FROM"] = shopEmail

	return settings
}

func (s projectServer) invite(ctx context.Context, all ...invitation) error {
	for _, one := range all {
		body := "{" + field("email", one.email) + "," + field("subject", one.subject) + "," + field("text", one.text) + "}"
		if err := s.client.Post(ctx, "/v1/invitations", body).Is(http.StatusCreated); err != nil {
			return err
		}
	}

	return nil
}

// waitForTries gives the tries for this address, once there are enough of them.
func (s serverWithMail) waitForTries(ctx context.Context, count int, email string) ([]smtp.Try, error) {
	var found []smtp.Try

	err := askUntilRight(ctx, func() error {
		if found = s.triesFor(email); len(found) < count {
			return fmt.Errorf("the mail server received %d tries, expected %d", len(found), count)
		}

		return nil
	})

	return found, err
}

func (s serverWithMail) triesFor(email string) []smtp.Try {
	var found []smtp.Try

	for _, one := range s.mail.Tries() {
		if one.Recipient == email {
			found = append(found, one)
		}
	}

	return found
}
