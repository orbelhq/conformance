package openid

import (
	"crypto/tls"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
)

const (
	companyRealm = "/realms/staff"
	companyKeys  = companyRealm + "/protocol/openid-connect/certs"
)

// Company plays the sign in service of a company, such as Keycloak: its users already have their account there.
type Company struct {
	*Provider

	server      *httptest.Server
	connections atomic.Int64
	requests    atomic.Int64
	isSilent    atomic.Bool
	givenUp     atomic.Int64
}

// StartCompany answers on a free port of this machine, with HTTPS when it receives a certificate.
func StartCompany(certificates ...tls.Certificate) (*Company, error) {
	company := new(Company)
	company.server = httptest.NewUnstartedServer(http.HandlerFunc(company.answer))
	company.server.Config.ConnState = company.countNewConnection
	// A core that does not trust the certificate leaves: this is no error.
	company.server.Config.ErrorLog = log.New(io.Discard, "", 0)

	if len(certificates) == 0 {
		company.server.Start()
	} else {
		company.server.TLS = &tls.Config{Certificates: certificates, MinVersion: tls.VersionTLS12}
		company.server.StartTLS()
	}

	provider, err := newProvider(company.server.URL+companyRealm, company.server.URL+companyKeys)
	company.Provider = provider

	return company, err
}

// Address is the one of the service, which each of its tokens also names.
func (c *Company) Address() string { return c.issuer }

// Host is the address of this machine, with the port.
func (c *Company) Host() string { return c.server.Listener.Addr().String() }

// Connections counts even those that ask nothing.
func (c *Company) Connections() int64 { return c.connections.Load() }

// Requests counts everything that somebody asked, the address of the keys included.
func (c *Company) Requests() int64 { return c.requests.Load() }

// StopAnswering keeps each request open, until the caller gives up.
func (c *Company) StopAnswering() { c.isSilent.Store(true) }

// GivenUp counts the callers that stopped waiting for a silent company.
func (c *Company) GivenUp() int64 { return c.givenUp.Load() }

// Leave stops the service. It keeps its keys: it can still sign.
func (c *Company) Leave() { c.server.Close() }

// NewAccessToken gives a right token of this user, for this API.
func (c *Company) NewAccessToken(user, audience string) *Token {
	token := c.NewToken(user, audience, "")
	delete(token.Claims, "nonce")

	return token
}

func (c *Company) countNewConnection(_ net.Conn, state http.ConnState) {
	if state == http.StateNew {
		c.connections.Add(1)
	}
}

func (c *Company) answer(answer http.ResponseWriter, request *http.Request) {
	c.requests.Add(1)

	if c.isSilent.Load() {
		<-request.Context().Done()
		c.givenUp.Add(1)

		return
	}

	switch request.URL.Path {
	case companyRealm + "/.well-known/openid-configuration":
		c.showDiscovery(answer, request)
	case companyKeys:
		c.showKeys(answer, request)
	default:
		http.NotFound(answer, request)
	}
}
