package smtp

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"net/textproto"
	"strings"
	"unicode"
)

// Message is an e-mail, as a person reads it.
type Message struct {
	ID string
	// SenderName is empty when the e-mail only shows the address of its sender.
	SenderName string
	From       string
	To         string
	Subject    string
	Text       string
}

// Read parses the text of a try, as RFC 5322 and RFC 2045 describe it.
func (t Try) Read() (Message, error) {
	head, _, _ := strings.Cut(strings.ReplaceAll(t.Text, "\r\n", "\n"), "\n\n")
	if strings.ContainsFunc(head, func(one rune) bool { return one > unicode.MaxASCII }) {
		return Message{}, errors.New("a header is not in ASCII, and this server does not offer SMTPUTF8")
	}

	parsed, err := mail.ReadMessage(strings.NewReader(t.Text))
	if err != nil {
		return Message{}, fmt.Errorf("the e-mail cannot be read: %w", err)
	}

	var decoder mime.WordDecoder

	subject, err := decoder.DecodeHeader(parsed.Header.Get("Subject"))
	from, fromErr := onlyAddress(parsed.Header, "From")
	to, toErr := onlyAddress(parsed.Header, "To")
	text, textErr := plainText(textproto.MIMEHeader(parsed.Header), parsed.Body)

	return Message{
		ID: parsed.Header.Get("Message-ID"), SenderName: from.Name, From: from.Address, To: to.Address,
		Subject: subject, Text: text,
	}, errors.Join(err, fromErr, toErr, textErr)
}

func onlyAddress(header mail.Header, name string) (mail.Address, error) {
	addresses, err := header.AddressList(name)
	if err != nil {
		return mail.Address{}, fmt.Errorf("the header %s: %w", name, err)
	}

	if len(addresses) != 1 {
		return mail.Address{}, fmt.Errorf("the header %s has %d addresses", name, len(addresses))
	}

	return *addresses[0], nil
}

// plainText gives the text, even when a page in HTML comes beside it.
func plainText(header textproto.MIMEHeader, body io.Reader) (string, error) {
	kind, parameters, err := mime.ParseMediaType(header.Get("Content-Type"))
	if err != nil {
		return "", fmt.Errorf("the header Content-Type: %w", err)
	}

	if strings.HasPrefix(kind, "multipart/") {
		part, partErr := multipart.NewReader(body, parameters["boundary"]).NextRawPart()
		if partErr != nil {
			return "", partErr
		}

		return plainText(part.Header, part)
	}

	if kind != "text/plain" {
		return "", fmt.Errorf("the first part is %s, expected text/plain", kind)
	}

	written, err := io.ReadAll(decoded(header.Get("Content-Transfer-Encoding"), body))
	if err != nil {
		return "", err
	}

	text, err := inCharset(parameters["charset"], written)

	return strings.TrimRight(strings.ReplaceAll(text, "\r\n", "\n"), "\n"), err
}

// inCharset reads the bytes as the e-mail says to read them. Without a word, they are in ASCII.
func inCharset(charset string, written []byte) (string, error) {
	switch strings.ToLower(charset) {
	case "utf-8":
		return string(written), nil
	case "iso-8859-1":
		text := make([]rune, len(written))
		for place, one := range written {
			text[place] = rune(one)
		}

		return string(text), nil
	case "", "us-ascii":
		if bytes.ContainsFunc(written, func(one rune) bool { return one > unicode.MaxASCII }) {
			return "", errors.New("the text is not in ASCII, and the e-mail does not name its charset")
		}

		return string(written), nil
	default:
		return "", fmt.Errorf("the suite cannot read the charset %s", charset)
	}
}

func decoded(encoding string, body io.Reader) io.Reader {
	switch strings.ToLower(encoding) {
	case "base64":
		return base64.NewDecoder(base64.StdEncoding, body)
	case "quoted-printable":
		return quotedprintable.NewReader(body)
	default:
		return body
	}
}
