package smtp

import (
	"crypto/tls"
	"errors"
	"net"
	"net/smtp"
	"net/textproto"
	"testing"
)

func connect(t *testing.T, server trustedServer) *smtp.Client {
	t.Helper()

	var dialer net.Dialer

	connection, err := dialer.DialContext(t.Context(), "tcp", server.Address())
	if err != nil {
		t.Fatal(err)
	}

	client, err := smtp.NewClient(connection, "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}

	return client
}

func (s trustedServer) trustFor(host string) *tls.Config {
	trust := s.trust.Clone()
	trust.ServerName = host

	return trust
}

func TestTakesAnEmailAfterStartTLS(t *testing.T) {
	server := startServerWith(t, ListenWithStartTLS)
	client := connect(t, server)

	err := errors.Join(
		client.StartTLS(server.trustFor("127.0.0.1")), client.Auth(smtp.PlainAuth("", User, Password, "127.0.0.1")),
		writeLetter(client),
	)
	if err != nil || len(server.Tries()) != 1 || server.CommandsInClear() != 0 {
		t.Errorf("%v, %d tries, %d commands in clear", err, len(server.Tries()), server.CommandsInClear())
	}
}

func TestCountsWhatComesInClear(t *testing.T) {
	server := startServerWith(t, ListenWithStartTLS)

	if err := connect(t, server).Mail("shop@example.com"); err == nil || server.CommandsInClear() != 1 {
		t.Errorf("%v, %d commands in clear, expected a refusal and 1", err, server.CommandsInClear())
	}
}

func TestRefusesSignInsAsPlanned(t *testing.T) {
	server := startServer(t)
	server.WillRefuseSignIns(534)

	var refusal *textproto.Error
	if err := server.send(t, Password); !errors.As(err, &refusal) || refusal.Code != 534 || server.RefusedSignIns() != 1 {
		t.Errorf("%v, %d refusals, expected 534 and 1", err, server.RefusedSignIns())
	}

	server.WillTakeSignIns()

	if err := server.send(t, Password); err != nil {
		t.Error(err)
	}
}

func TestRefusesAnEmailBeforeTheSignInAsPlanned(t *testing.T) {
	server := startServer(t)
	server.WillRefuseSignIns(signInRequired)

	var refusal *textproto.Error
	if err := server.send(t, Password); !errors.As(err, &refusal) || refusal.Code != signInRequired {
		t.Errorf("%v, expected %d", err, signInRequired)
	}

	if server.RefusedSignIns() != 1 {
		t.Errorf("%d refusals, expected 1", server.RefusedSignIns())
	}
}

func TestRefusesStartTLSAsPlanned(t *testing.T) {
	server := startServerWith(t, ListenWithStartTLS)
	server.WillRefuseStartTLS()

	var refusal *textproto.Error
	if err := connect(t, server).StartTLS(server.trustFor("127.0.0.1")); !errors.As(err, &refusal) || refusal.Code != 454 {
		t.Errorf("%v, expected 454", err)
	}
}

func TestReadsNoHeaderInUTF8(t *testing.T) {
	for _, end := range []string{"\r\n", "\n"} {
		text := "From: Épicerie <shop@example.com>" + end + "To: a@example.com" + end + end + "Hello"
		if message, err := (Try{Text: text}).Read(); err == nil {
			t.Errorf("read %v, expected a refusal", message)
		}
	}
}
