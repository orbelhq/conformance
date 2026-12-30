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
	Password = "s3cret-of-the-mail"
)

// Answer is what the server says to one e-mail.
type Answer struct {
	// Recipient is the status that follows the address.
	Recipient int
	// Message is the status that follows the text. With LostAnswer, the connection closes without a word.
	Message int
}

// LostAnswer is not a status: the server has the message, and nobody knows it.
const LostAnswer = 0

const accepted = 250

// Try is one e-mail that a program tried to send. Its text is empty when the server refused the address.
type Try struct {
	Sender    string
	Recipient string
	Text      string
}

// Server keeps each try.
type Server struct {
	listener net.Listener

	mutex       sync.Mutex
	answers     []Answer
	tries       []Try
	connections int
	commands    int
}

// Listen starts a server that speaks TLS from the first byte.
func Listen(ctx context.Context, certificate tls.Certificate) (*Server, error) {
	return listen(ctx, func(listener net.Listener) net.Listener {
		return tls.NewListener(listener, &tls.Config{
			Certificates: []tls.Certificate{certificate}, MinVersion: tls.VersionTLS12,
		})
	})
}

// ListenInClear starts a server that cannot encrypt anything.
func ListenInClear(ctx context.Context) (*Server, error) {
	return listen(ctx, func(listener net.Listener) net.Listener { return listener })
}

func listen(ctx context.Context, wrap func(net.Listener) net.Listener) (*Server, error) {
	var configuration net.ListenConfig

	listener, err := configuration.Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}

	server := &Server{listener: wrap(listener), answers: []Answer{{accepted, accepted}}}
	go server.accept()

	return server, nil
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

func (s *Server) nextAnswer() Answer {
	s.mutex.Lock()
	defer s.mutex.Unlock()

	answer := s.answers[0]
	if len(s.answers) > 1 {
		s.answers = s.answers[1:]
	}

	return answer
}
