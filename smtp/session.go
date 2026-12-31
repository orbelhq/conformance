package smtp

import (
	"crypto/tls"
	"encoding/base64"
	"errors"
	"net"
	"net/textproto"
	"strings"
)

// errEnd closes the connection.
var errEnd = errors.New("the session ends")

// session is one connection of a program, as RFC 5321 describes it.
type session struct {
	server     *Server
	connection net.Conn
	lines      *textproto.Conn
	isKnown    bool
	try        Try
	answer     Answer
	commands   map[string]func(string) error
}

func newSession(server *Server, connection net.Conn) *session {
	s := &session{server: server, connection: connection, lines: textproto.NewConn(connection)}
	s.commands = map[string]func(string) error{
		"EHLO":     s.greet,
		"HELO":     func(string) error { return s.say(accepted, "localhost") },
		"STARTTLS": s.encrypt,
		"AUTH":     s.recognize,
		"MAIL":     s.begin,
		"RCPT":     s.address,
		"DATA":     s.receive,
		"RSET":     func(string) error { return s.say(accepted, "forgotten") },
		"NOOP":     func(string) error { return s.say(accepted, "still here") },
		"QUIT":     func(string) error { return errors.Join(s.say(221, "bye"), errEnd) },
	}

	return s
}

// run ends without a word when the program leaves: the check sees what the server kept.
func (s *session) run() {
	err := s.say(220, "localhost ESMTP")
	for err == nil {
		err = s.obey()
	}

	if err = s.lines.Close(); err != nil {
		return
	}
}

func (s *session) obey() error {
	line, err := s.lines.ReadLine()
	if err != nil {
		return err
	}

	name, rest, _ := strings.Cut(line, " ")

	command, isKnown := s.commands[strings.ToUpper(name)]
	if !isKnown {
		return s.say(502, "this command does not exist here")
	}

	return command(rest)
}

func (s *session) say(status int, text string) error {
	return s.lines.PrintfLine("%d %s", status, text)
}

func (s *session) greet(string) error {
	const signIn = "AUTH PLAIN LOGIN"

	offersStartTLS, refusesStartTLS := s.server.offersStartTLS()

	switch {
	case !offersStartTLS || s.isEncrypted():
		return s.sayLines("localhost", signIn)
	case refusesStartTLS:
		return s.sayLines("localhost", "STARTTLS", signIn)
	default:
		return s.sayLines("localhost", "STARTTLS")
	}
}

// sayLines answers with all these lines, and only the last one has a space after its status.
func (s *session) sayLines(lines ...string) error {
	last := len(lines) - 1
	for _, line := range lines[:last] {
		if err := s.lines.PrintfLine("%d-%s", accepted, line); err != nil {
			return err
		}
	}

	return s.say(accepted, lines[last])
}

func (s *session) isEncrypted() bool {
	_, isEncrypted := s.connection.(*tls.Conn)

	return isEncrypted
}

// encrypt forgets all that came before, as RFC 3207 asks.
func (s *session) encrypt(string) error {
	offersStartTLS, refusesStartTLS := s.server.offersStartTLS()

	if !offersStartTLS || s.isEncrypted() {
		return s.say(502, "this command does not exist here")
	}

	if refusesStartTLS {
		return s.say(454, "nothing can be encrypted now")
	}

	if err := s.say(220, "encrypt now"); err != nil {
		return err
	}

	s.connection = tls.Server(s.connection, s.server.startTLS)
	s.lines, s.isKnown, s.try = textproto.NewConn(s.connection), false, Try{}

	return nil
}

func (s *session) countCommand() {
	s.server.count(func() {
		s.server.commands++

		if !s.isEncrypted() {
			s.server.commandsInClear++
		}
	})
}

// recognize reads the two ways that every provider knows: PLAIN and LOGIN.
func (s *session) recognize(rest string) error {
	s.countCommand()

	way, first, _ := strings.Cut(rest, " ")

	var given string

	switch strings.ToUpper(way) {
	case "PLAIN":
		given = s.decode(first, "")
	case "LOGIN":
		given = "\x00" + s.decode(first, "Username:") + "\x00" + s.decode("", "Password:")
	default:
		return s.say(504, "write PLAIN or LOGIN")
	}

	if refusal := s.server.signInRefusalAfter("AUTH"); refusal != 0 {
		return s.say(refusal, "sign in refused")
	}

	s.isKnown = strings.HasSuffix(given, "\x00"+User+"\x00"+Password)
	if !s.isKnown {
		return s.say(535, "this account is unknown")
	}

	return s.say(235, "welcome")
}

// decode asks for the text when the program did not write it on the same line. A wrong text is an unknown account.
func (s *session) decode(text, question string) string {
	if text == "" {
		if s.say(334, base64.StdEncoding.EncodeToString([]byte(question))) != nil {
			return ""
		}

		text = s.nextLine()
	}

	decoded, err := base64.StdEncoding.DecodeString(text)
	if err != nil {
		return ""
	}

	return string(decoded)
}

func (s *session) nextLine() string {
	line, err := s.lines.ReadLine()
	if err != nil {
		return ""
	}

	return line
}

func (s *session) begin(rest string) error {
	s.countCommand()

	if refusal := s.server.signInRefusalAfter("MAIL"); refusal != 0 || !s.isKnown {
		return s.say(signInRequired, "sign in first")
	}

	s.try, s.answer = Try{Sender: addressIn(rest)}, s.server.nextAnswer()

	return s.say(accepted, "go on")
}

// address repeats the address in its refusal, as many servers do.
func (s *session) address(rest string) error {
	if s.try.Sender == "" {
		return s.say(503, "no sender was accepted")
	}

	s.try.Recipient = addressIn(rest)
	if s.answer.Recipient != accepted {
		s.keep()
	}

	return s.say(s.answer.Recipient, "<"+s.try.Recipient+">")
}

func (s *session) receive(string) error {
	if s.try.Recipient == "" || s.answer.Recipient != accepted {
		return s.say(503, "no recipient was accepted")
	}

	if err := s.say(354, "end with a dot"); err != nil {
		return err
	}

	text, err := s.lines.ReadDotBytes()
	if err != nil {
		return err
	}

	s.try.Text = string(text)
	s.keep()

	if s.answer.Message == LostAnswer {
		return errEnd
	}

	return s.say(s.answer.Message, "<"+s.try.Recipient+">")
}

func (s *session) keep() {
	s.server.count(func() { s.server.tries = append(s.server.tries, s.try) })
}

// addressIn reads `FROM:<ada@example.com> SIZE=12`.
func addressIn(text string) string {
	_, after, _ := strings.Cut(text, "<")
	address, _, _ := strings.Cut(after, ">")

	return address
}
