// Package openid plays Google and Apple, for a program that reads their ID tokens (OpenID Connect).
package openid

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"slices"
	"time"
)

const (
	googleHost     = "accounts.google.com"
	googleKeysHost = "www.googleapis.com"
	appleHost      = "appleid.apple.com"

	thisMachine = "127.0.0.1"
	port        = "443"
	headerLimit = 5 * time.Second
)

// Providers is one server that answers by the names of Google and of Apple.
type Providers struct {
	Google, Apple *Provider
	// AppleGrants are the codes that Apple gives with its ID tokens.
	AppleGrants *AppleGrants

	server *http.Server
	ended  chan error
}

// Hosts are the names that must lead to this machine.
func Hosts() []string { return []string{googleHost, googleKeysHost, appleHost} }

// Listen answers on the port of HTTPS. The names must lead to this machine already.
func Listen(ctx context.Context, certificates ...tls.Certificate) (*Providers, error) {
	for _, host := range Hosts() {
		if err := leadsHere(ctx, host); err != nil {
			return nil, err
		}
	}

	google, googleErr := newProvider("https://"+googleHost, "https://"+googleKeysHost+"/oauth2/v3/certs")
	apple, appleErr := newProvider("https://"+appleHost, "https://"+appleHost+"/auth/keys")

	team, teamErr := NewAppleTeam()

	if err := errors.Join(googleErr, appleErr, teamErr); err != nil {
		return nil, err
	}

	grants := &AppleGrants{Team: team, signer: apple}

	listener, err := new(net.ListenConfig).Listen(ctx, "tcp", net.JoinHostPort(thisMachine, port))
	if err != nil {
		return nil, fmt.Errorf("the checks of Google and Apple need the port of HTTPS: %w", err)
	}

	providers := &Providers{
		Google: google, Apple: apple, AppleGrants: grants,
		server: &http.Server{Handler: routes(google, apple, grants), ReadHeaderTimeout: headerLimit},
		ended:  make(chan error, 1),
	}

	go func() {
		providers.ended <- providers.server.Serve(tls.NewListener(listener, &tls.Config{
			Certificates: certificates, MinVersion: tls.VersionTLS12,
		}))
	}()

	return providers, nil
}

// Close ends the server, and gives what went wrong while it ran.
func (p *Providers) Close() error {
	err := p.server.Close()
	if ended := <-p.ended; !errors.Is(ended, http.ErrServerClosed) {
		err = errors.Join(err, ended)
	}

	return err
}

func routes(google, apple *Provider, grants *AppleGrants) http.Handler {
	known := http.NewServeMux()
	known.HandleFunc("GET "+googleHost+"/.well-known/openid-configuration", google.showDiscovery)
	known.HandleFunc("GET "+googleKeysHost+"/oauth2/v3/certs", google.showKeys)
	known.HandleFunc("GET "+appleHost+"/.well-known/openid-configuration", apple.showDiscovery)
	known.HandleFunc("GET "+appleHost+"/auth/keys", apple.showKeys)
	known.HandleFunc("POST "+appleHost+"/auth/token", grants.giveRefreshToken)
	known.HandleFunc("POST "+appleHost+"/auth/revoke", grants.revoke)

	return known
}

func leadsHere(ctx context.Context, host string) error {
	addresses, err := net.DefaultResolver.LookupHost(ctx, host)
	if err == nil && slices.ContainsFunc(addresses, func(one string) bool { return one != thisMachine }) {
		err = fmt.Errorf("it leads to %v", addresses)
	}

	if err != nil {
		return fmt.Errorf("the name %s must lead to %s, in /etc/hosts or with --add-host of Docker: %w",
			host, thisMachine, err)
	}

	return nil
}

func writeJSON(answer http.ResponseWriter, content any) {
	answer.Header().Set("Content-Type", "application/json")

	// The program can have left: the check sees it in what the program answers.
	if err := json.NewEncoder(answer).Encode(content); err != nil {
		return
	}
}
