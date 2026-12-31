package smtp

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/smtp"
	"net/textproto"
	"testing"
)

const letter = "From: =?utf-8?Q?=C3=89picerie?= <shop@example.com>\r\n" +
	"To: ada@example.com\r\nMessage-ID: <1@example.com>\r\n" +
	"Subject: =?utf-8?B?UmXDp3U=?=\r\nContent-Type: text/plain; charset=utf-8\r\n" +
	"Content-Transfer-Encoding: base64\r\n\r\nSGVsbG8KLgpBZGE=\r\n"

// trustedServer is a server, with the configuration of a program that trusts it.
type trustedServer struct {
	*Server

	trust *tls.Config
}

func startServer(t *testing.T) trustedServer {
	t.Helper()

	return startServerWith(t, Listen)
}

func startServerWith(
	t *testing.T, listen func(context.Context, string, tls.Certificate) (*Server, error),
) trustedServer {
	t.Helper()

	authority, err := NewAuthority()
	if err != nil {
		t.Fatal(err)
	}

	certificate, err := authority.CertificateFor("127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}

	server, err := listen(t.Context(), AnyFreeAddress, certificate)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		if err := server.Close(); err != nil {
			t.Error(err)
		}
	})

	trusted := x509.NewCertPool()
	trusted.AppendCertsFromPEM(authority.PEM())

	return trustedServer{server, &tls.Config{RootCAs: trusted, MinVersion: tls.VersionTLS12}}
}

func (s trustedServer) send(t *testing.T, password string) error {
	t.Helper()

	dialer := tls.Dialer{Config: s.trust}

	connection, err := dialer.DialContext(t.Context(), "tcp", s.Address())
	if err != nil {
		return err
	}

	client, err := smtp.NewClient(connection, "127.0.0.1")
	if err != nil {
		return err
	}

	if password != "" {
		err = client.Auth(smtp.PlainAuth("", User, password, "127.0.0.1"))
	}

	if err != nil {
		return err
	}

	return writeLetter(client)
}

func writeLetter(client *smtp.Client) error {
	if err := errors.Join(client.Mail("shop@example.com"), client.Rcpt("ada@example.com")); err != nil {
		return err
	}

	text, err := client.Data()
	if err != nil {
		return err
	}

	_, err = text.Write([]byte(letter))

	return errors.Join(err, text.Close())
}

func TestReadsAnEmail(t *testing.T) {
	server := startServer(t)

	if err := server.send(t, Password); err != nil {
		t.Fatal(err)
	}

	tries := server.Tries()
	if len(tries) != 1 || tries[0].Sender != "shop@example.com" || tries[0].Recipient != "ada@example.com" {
		t.Fatalf("unexpected tries: %v", tries)
	}

	message, err := tries[0].Read()
	expected := Message{"<1@example.com>", "Épicerie", "shop@example.com", "ada@example.com", "Reçu", "Hello\n.\nAda"}

	if err != nil || message != expected {
		t.Errorf("read %q, %v", message, err)
	}
}

func TestRefusesAnUnknownAccount(t *testing.T) {
	server := startServer(t)

	for password, status := range map[string]int{"": 530, "wrong": 535} {
		var refusal *textproto.Error
		if err := server.send(t, password); !errors.As(err, &refusal) || refusal.Code != status {
			t.Errorf("with the password %q: %v, expected %d", password, err, status)
		}
	}

	if tries := server.Tries(); len(tries) != 0 {
		t.Errorf("unexpected tries: %v", tries)
	}
}

func TestAnswersAsPlanned(t *testing.T) {
	server := startServer(t)
	server.WillAnswer(Answer{Recipient: 550}, Answer{accepted, 451}, Answer{accepted, LostAnswer})

	for _, status := range []int{550, 451} {
		var refusal *textproto.Error
		if err := server.send(t, Password); !errors.As(err, &refusal) || refusal.Code != status {
			t.Errorf("the answer is %v, expected %d", err, status)
		}
	}

	if err := server.send(t, Password); err == nil {
		t.Error("the answer came, expected none")
	}

	if tries := server.Tries(); len(tries) != 3 || tries[0].Text != "" || tries[2].Text == "" {
		t.Errorf("unexpected tries: %v", tries)
	}
}

func TestIsRefusedByAProgramThatDoesNotTrustIt(t *testing.T) {
	server := startServer(t)

	server.trust = &tls.Config{MinVersion: tls.VersionTLS12}

	if err := server.send(t, Password); err == nil {
		t.Error("the certificate was accepted")
	}

	if server.Commands() != 0 {
		t.Error("the server received commands")
	}
}

func TestReadsTheCharsetThatAnEmailNames(t *testing.T) {
	head := "From: a@example.com\r\nTo: b@example.com\r\nContent-Type: text/plain"

	for charset, text := range map[string]string{
		"; charset=utf-8": "\xc3\xa0", "; charset=ISO-8859-1": "\xe0",
	} {
		message, err := Try{Text: head + charset + "\r\n\r\n" + text}.Read()
		if err != nil || message.Text != "à" {
			t.Errorf("%s: read %q, %v", charset, message.Text, err)
		}
	}

	for _, charset := range []string{"", "; charset=us-ascii", "; charset=utf-7"} {
		if message, err := (Try{Text: head + charset + "\r\n\r\n\xc3\xa0"}).Read(); err == nil {
			t.Errorf("%s: read %q, expected a refusal", charset, message.Text)
		}
	}
}
