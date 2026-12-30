package checks

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
)

// sentContent is the body of a call, in the forms that the witness `services` knows.
type sentContent struct {
	mediaType string
	// field and file are empty in a body that has none.
	field, file, text string
}

// serviceText is what the witness sends in each form of body.
const serviceText = "Café & co"

// contentOf gives what a service must receive for each value of the field `body`.
func contentOf(body string) sentContent {
	switch body {
	case "json":
		return sentContent{mediaType: "application/json", field: "text", text: serviceText}
	case "form":
		return sentContent{mediaType: "application/x-www-form-urlencoded", field: "text", text: serviceText}
	case "file":
		return sentContent{"multipart/form-data", "document", "letter.txt text/plain", serviceText}
	case "text":
		return sentContent{mediaType: "text/csv", text: serviceText}
	default:
		return sentContent{}
	}
}

// readContent also gives the body as it came. It says in `text` why a body cannot be read.
func readContent(request *http.Request) (content sentContent, body string) {
	whole, err := io.ReadAll(request.Body)
	if err != nil {
		return sentContent{text: err.Error()}, ""
	}

	return parseContent(request.Header.Get("Content-Type"), whole), string(whole)
}

func parseContent(contentType string, body []byte) sentContent {
	if len(body) == 0 {
		return sentContent{}
	}

	mediaType, parameters, err := mime.ParseMediaType(contentType)
	if err != nil {
		return sentContent{text: err.Error()}
	}

	content := sentContent{mediaType: mediaType, text: string(body)}

	switch mediaType {
	case "application/json":
		err = content.readJSON(body)
	case "application/x-www-form-urlencoded":
		err = content.readForm(string(body))
	case "multipart/form-data":
		err = content.readFile(multipart.NewReader(bytes.NewReader(body), parameters["boundary"]))
	}

	if err != nil {
		content.text = err.Error()
	}

	return content
}

func (c *sentContent) readJSON(body []byte) error {
	var fields map[string]string

	if err := json.Unmarshal(body, &fields); err != nil {
		return err
	}

	c.field, c.text = "text", fields["text"]

	return hasOneField(len(fields))
}

func (c *sentContent) readForm(body string) error {
	fields, err := url.ParseQuery(body)
	if err != nil {
		return err
	}

	c.field, c.text = "text", fields.Get("text")

	return hasOneField(len(fields))
}

func hasOneField(count int) error {
	if count != 1 {
		return fmt.Errorf("the body has %d fields, expected 1", count)
	}

	return nil
}

func (c *sentContent) readFile(parts *multipart.Reader) error {
	part, err := parts.NextPart()
	if err != nil {
		return err
	}

	content, err := io.ReadAll(part)
	if err != nil {
		return err
	}

	mediaType, _, err := mime.ParseMediaType(part.Header.Get("Content-Type"))
	if err != nil {
		return err
	}

	c.field, c.text = part.FormName(), string(content)
	c.file = part.FileName() + " " + mediaType

	if _, err = parts.NextPart(); !errors.Is(err, io.EOF) {
		return errors.New("the body has more than one part")
	}

	return nil
}
