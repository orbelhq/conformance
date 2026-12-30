package checks

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/orbelhq/conformance/api"
)

const (
	shortestNonce = 22
	longestNonce  = 64
)

// requestSignature is how a program signs a request (RFC 9421). A check changes one part of it.
type requestSignature struct {
	secret    string
	authority string
	label     string
	// parameters are written as they are sent: a text has its quotes.
	parameters map[string]string
	// unsigned are the parts of the request that the signature leaves out.
	unsigned []string
	// isReversed writes the parts and the parameters in the opposite order.
	isReversed bool
}

func newRequestSignature(authority string, key signingKey) *requestSignature {
	signature := &requestSignature{
		secret: key.SigningSecret, authority: authority, label: "client", parameters: map[string]string{},
	}
	signature.setCreated(0)
	signature.setText("keyid", key.ID)
	signature.setText("nonce", newNonce(shortestNonce))

	return signature
}

// newNonce gives a text at random, of at most 78 characters.
func newNonce(length int) string {
	return (rand.Text() + rand.Text() + rand.Text())[:length]
}

// setCreated dates the signature, counted from now.
func (s *requestSignature) setCreated(delay time.Duration) {
	s.parameters["created"] = unixTime(delay)
}

// setExpires says when the signature ends, counted from now.
func (s *requestSignature) setExpires(delay time.Duration) {
	s.parameters["expires"] = unixTime(delay)
}

func unixTime(delay time.Duration) string {
	return strconv.FormatInt(time.Now().Add(delay).Unix(), 10)
}

func (s *requestSignature) setText(parameter, text string) {
	s.parameters[parameter] = `"` + text + `"`
}

// sign gives the same request with its signature, and with the digest of its body.
func (s *requestSignature) sign(request api.Request) api.Request {
	headers := map[string]string{}
	if request.Body != "" {
		headers["Content-Type"] = "application/json"
		headers["Content-Digest"] = contentDigestOf(request.Body)
	}

	maps.Copy(headers, request.Headers)
	request.Headers = headers

	covered := s.coveredBy(request)
	parameters := s.signatureParameters(covered)
	base := signatureBase(covered, s.partsOf(request), parameters)

	headers["Signature-Input"] = s.label + "=" + parameters
	headers["Signature"] = s.label + "=:" + base64.StdEncoding.EncodeToString(hmacSHA256(s.secret, base)) + ":"

	return request
}

// contentDigestOf writes the SHA-256 of a body, as RFC 9530 asks.
func contentDigestOf(body string) string {
	hash := sha256.Sum256([]byte(body))

	return "sha-256=:" + base64.StdEncoding.EncodeToString(hash[:]) + ":"
}

// coveredBy names the parts to sign: the four of every request, then each header that is sent.
func (s *requestSignature) coveredBy(request api.Request) []string {
	covered := []string{"@method", "@authority", "@path", "@query"}
	for _, name := range slices.Sorted(maps.Keys(request.Headers)) {
		covered = append(covered, strings.ToLower(name))
	}

	return s.inOrder(slices.DeleteFunc(covered, func(name string) bool { return slices.Contains(s.unsigned, name) }))
}

func (s *requestSignature) inOrder(names []string) []string {
	if s.isReversed {
		slices.Reverse(names)
	}

	return names
}

func (s *requestSignature) partsOf(request api.Request) map[string]string {
	path, query, _ := strings.Cut(request.Path, "?")
	parts := map[string]string{
		"@method": request.Method, "@authority": s.authority, "@path": path, "@query": "?" + query,
	}

	for name, value := range request.Headers {
		parts[strings.ToLower(name)] = value
	}

	return parts
}

func (s *requestSignature) signatureParameters(covered []string) string {
	written := `("` + strings.Join(covered, `" "`) + `")`
	for _, name := range s.inOrder(slices.Sorted(maps.Keys(s.parameters))) {
		written += ";" + name + "=" + s.parameters[name]
	}

	return written
}

// signatureBase is the text that is signed.
func signatureBase(covered []string, parts map[string]string, parameters string) string {
	base := ""
	for _, name := range covered {
		base += `"` + name + `": ` + parts[name] + "\n"
	}

	return base + `"@signature-params": ` + parameters
}

// transferOf is the request that orders a transfer of this amount.
func transferOf(amount int) api.Request {
	return api.Request{Method: http.MethodPost, Path: transfers, Body: `{"amount":` + strconv.Itoa(amount) + "}"}
}

func readOfTransfers() api.Request {
	return api.Request{Method: http.MethodGet, Path: transfers}
}
