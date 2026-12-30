package checks

import (
	"context"
	"crypto/tls"
	"errors"
	"sync"

	"github.com/orbelhq/conformance/openid"
	"github.com/orbelhq/conformance/smtp"
)

// sharedProviders serves the checks that run together: the names of Google and Apple lead to one port of this machine.
type sharedProviders struct {
	// turn is held for writing by a check that counts what every server asks.
	turn sync.RWMutex

	mutex   sync.Mutex
	users   int
	running trustedProviders
}

// trustedProviders comes with the authority of its certificates.
type trustedProviders struct {
	*openid.Providers

	authority smtp.Authority
}

func (s *sharedProviders) together(ctx context.Context, run func(trustedProviders) error) error {
	s.turn.RLock()
	defer s.turn.RUnlock()

	return s.use(ctx, run)
}

func (s *sharedProviders) alone(ctx context.Context, run func(trustedProviders) error) error {
	s.turn.Lock()
	defer s.turn.Unlock()

	return s.use(ctx, run)
}

func (s *sharedProviders) use(ctx context.Context, run func(trustedProviders) error) error {
	opened, err := s.open(ctx)
	if err != nil {
		return err
	}

	return errors.Join(run(opened), s.leave())
}

// open starts the providers for the first check that needs them.
func (s *sharedProviders) open(ctx context.Context) (trustedProviders, error) {
	s.mutex.Lock()
	defer s.mutex.Unlock()

	if s.users == 0 {
		started, err := startProviders(ctx)
		if err != nil {
			return started, err
		}

		s.running = started
	}

	s.users++

	return s.running, nil
}

// leave stops the providers after the last check.
func (s *sharedProviders) leave() error {
	s.mutex.Lock()
	defer s.mutex.Unlock()

	if s.users--; s.users > 0 {
		return nil
	}

	return s.running.Close()
}

func startProviders(ctx context.Context) (trustedProviders, error) {
	authority, err := smtp.NewAuthority()
	if err != nil {
		return trustedProviders{}, err
	}

	var certificates []tls.Certificate

	for _, host := range openid.Hosts() {
		certificate, certificateErr := authority.CertificateFor(host)
		certificates, err = append(certificates, certificate), errors.Join(err, certificateErr)
	}

	if err != nil {
		return trustedProviders{}, err
	}

	providers, err := openid.Listen(ctx, certificates...)

	return trustedProviders{providers, authority}, err
}
