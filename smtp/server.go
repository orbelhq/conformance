package smtp

import (
	"context"
	"crypto/tls"
	"net"
	"slices"
	"sync"
)

// The account that a program must use.
const (
	User     = "shop"
	Password = "s3cret@of-the-mail"
)

// AnyFreeAddress is an address of this machine, with a port that nothing uses.
const AnyFreeAddress = "127.0.0.1:0"

// Answer is what the server says to one e-mail.
type Answer struct {
	// Recipient is the status that follows the address.
	Recipient int
	// Message is the status that follows the text. With LostAnswer, the connection closes without a word.
	Message int
}

// LostAnswer is not a status: the server has the message, and nobody knows it.
const LostAnswer = 0

const (
	accepted       = 250
	signInRequired = 530
)

// Try is one e-mail that a program tried to send. Its text is empty when the server refused the address.
type Try struct {
	Sender    string
	Recipient string
	Text      string
}

// Server keeps each try.
type Server struct {
	listener net.Listener
	// startTLS is nil when the server does not know the command STARTTLS.
	startTLS *tls.Config

	mutex   sync.Mutex
	answers []Answer
	// signInRefusal is 0 when the server takes the right account.
	signInRefusal   int
	refusesStartTLS bool
	refusedSignIns  int
	tries           []Try
	connections     int
	commands        int
	commandsInClear int
}

// Listen starts a server that speaks TLS from the first byte.
func Listen(ctx context.Context, address string, certificate tls.Certificate) (*Server, error) {
	listener, err := listen(ctx, address)
	if err != nil {
		return nil, err
	}

	return serve(tls.NewListener(listener, tlsConfigWith(certificate)), nil), nil
}

// ListenWithStartTLS starts a server that encrypts when the program asks for it, as RFC 3207 describes it.
func ListenWithStartTLS(ctx context.Context, address string, certificate tls.Certificate) (*Server, error) {
	listener, err := listen(ctx, address)
	if err != nil {
		return nil, err
	}

	return serve(listener, tlsConfigWith(certificate)), nil
}

// ListenInClear starts a server that cannot encrypt anything.
func ListenInClear(ctx context.Context) (*Server, error) {
	listener, err := listen(ctx, AnyFreeAddress)
	if err != nil {
		return nil, err
	}

	return serve(listener, nil), nil
}

func listen(ctx context.Context, address string) (net.Listener, error) {
	var configuration net.ListenConfig

	return configuration.Listen(ctx, "tcp", address)
}

func tlsConfigWith(certificate tls.Certificate) *tls.Config {
	return &tls.Config{Certificates: []tls.Certificate{certificate}, MinVersion: tls.VersionTLS12}
}

func serve(listener net.Listener, startTLS *tls.Config) *Server {
	server := &Server{listener: listener, startTLS: startTLS, answers: []Answer{{accepted, accepted}}}
	go server.accept()

	return server
}

func (s *Server) accept() {
	for {
		connection, err := s.listener.Accept()
		if err != nil {
			return
		}

		s.count(func() { s.connections++ })

		go newSession(s, connection).run()
	}
}

func (s *Server) count(change func()) {
	s.mutex.Lock()
	defer s.mutex.Unlock()

	change()
}

// Address is the IP address and the port.
func (s *Server) Address() string { return s.listener.Addr().String() }

// Close takes no new connection.
func (s *Server) Close() error { return s.listener.Close() }

// WillAnswer says the answers to the next e-mails, in order. The last one stays.
func (s *Server) WillAnswer(answers ...Answer) {
	s.count(func() { s.answers = answers })
}

// WillAccept takes every e-mail from now on.
func (s *Server) WillAccept() { s.WillAnswer(Answer{accepted, accepted}) }

// WillRefuseSignIns answers this status to every account, even the right one.
func (s *Server) WillRefuseSignIns(status int) {
	s.count(func() { s.signInRefusal, s.refusedSignIns = status, 0 })
}

// WillTakeSignIns takes the right account again.
func (s *Server) WillTakeSignIns() { s.WillRefuseSignIns(0) }

// WillRefuseStartTLS still offers STARTTLS, then refuses it, and offers to sign in in clear.
func (s *Server) WillRefuseStartTLS() {
	s.count(func() { s.refusesStartTLS = true })
}

// RefusedSignIns counts the refusals since the last call of WillRefuseSignIns.
func (s *Server) RefusedSignIns() int {
	s.mutex.Lock()
	defer s.mutex.Unlock()

	return s.refusedSignIns
}

// Tries gives the e-mails in the order in which they came.
func (s *Server) Tries() []Try {
	s.mutex.Lock()
	defer s.mutex.Unlock()

	return slices.Clone(s.tries)
}

// Connections counts every connection, even one that a program closed at once.
func (s *Server) Connections() int {
	s.mutex.Lock()
	defer s.mutex.Unlock()

	return s.connections
}

// Commands counts what a program gave after its greeting: a password, or the beginning of an e-mail.
func (s *Server) Commands() int {
	s.mutex.Lock()
	defer s.mutex.Unlock()

	return s.commands
}

// CommandsInClear counts those of these commands that came before the connection was encrypted.
func (s *Server) CommandsInClear() int {
	s.mutex.Lock()
	defer s.mutex.Unlock()

	return s.commandsInClear
}

// signInRefusalAfter gives the planned refusal and counts it, or gives 0. RFC 4954 gives 530 to MAIL, and the others to
// AUTH.
func (s *Server) signInRefusalAfter(command string) int {
	s.mutex.Lock()
	defer s.mutex.Unlock()

	if s.signInRefusal == 0 || (s.signInRefusal == signInRequired) != (command == "MAIL") {
		return 0
	}

	s.refusedSignIns++

	return s.signInRefusal
}

func (s *Server) offersStartTLS() (offers, refuses bool) {
	s.mutex.Lock()
	defer s.mutex.Unlock()

	return s.startTLS != nil, s.refusesStartTLS
}

func (s *Server) nextAnswer() Answer {
	s.mutex.Lock()
	defer s.mutex.Unlock()

	answer := s.answers[0]
	if len(s.answers) > 1 {
		s.answers = s.answers[1:]
	}

	return answer
}
