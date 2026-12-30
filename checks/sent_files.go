package checks

import (
	"bytes"
	"errors"
	"mime/multipart"
	"net/textproto"
	"strings"
)

const (
	pdfType = "application/pdf"
	pngType = "image/png"
	zipType = "application/zip"

	// punctuatedName has what people write, and what a header must not take for its own punctuation.
	punctuatedName = "reçu d'Ada; 1.pdf"
)

// sentFile is a file that a caller sends.
type sentFile struct {
	name string
	// mediaType is what the caller says of the content, or nothing.
	mediaType string
	content   string
	// mark is a random text of the content. It finds the file where it is stored, and also a part of it.
	mark string
}

func newPDF() sentFile {
	return newFile(pdfType, "%PDF-1.7\n")
}

// newPNG has the signature of a PNG image, and its first chunk: one pixel.
func newPNG() sentFile {
	const (
		signature = "\x89PNG\r\n\x1a\n"
		header    = "\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x00\x00\x00\x00:~\x9bU"
	)

	return newFile(pngType, signature+header)
}

// newZip has the first header of a ZIP archive.
func newZip() sentFile {
	return newFile(zipType, "PK\x03\x04\x14"+strings.Repeat("\x00", 25))
}

// newJPEG has the first segment of a JPEG image.
func newJPEG() sentFile {
	return newFile("image/jpeg", "\xff\xd8\xff\xe0\x00\x10JFIF\x00\x01\x01\x00\x00\x01\x00\x01\x00\x00")
}

// newWebP has the header of a WebP image.
func newWebP() sentFile {
	return newFile("image/webp", "RIFF\x40\x00\x00\x00WEBPVP8 \x34\x00\x00\x00")
}

// newSVG holds a script, as an attack does.
func newSVG() sentFile {
	file := newFile("image/svg+xml", `<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script><desc>`)
	file.content += "</desc></svg>"

	return file
}

// newGIF has the header of a GIF image of one pixel. Only the pictures accept this type.
func newGIF() sentFile {
	return newFile("image/gif", "GIF89a\x01\x00\x01\x00\x00\x00\x00")
}

func newFile(mediaType, firstBytes string) sentFile {
	mark := randomText()

	return sentFile{"proof", mediaType, firstBytes + mark, mark}
}

func (f sentFile) named(name string) sentFile {
	f.name = name

	return f
}

func (f sentFile) announcedAs(mediaType string) sentFile {
	f.mediaType = mediaType

	return f
}

// paddedTo adds zeros at the end, up to this number of bytes.
func (f sentFile) paddedTo(size int) sentFile {
	f.content += strings.Repeat("\x00", size-len(f.content))

	return f
}

// form is a body `multipart/form-data`, as RFC 7578 says it.
type form struct {
	contentType string
	body        string
}

// formWith holds the file, then the outcome that the action must have.
func (f sentFile) formWith(outcome string) (form, error) {
	var body bytes.Buffer

	writer := multipart.NewWriter(&body)
	header := textproto.MIMEHeader{"Content-Disposition": {multipart.FileContentDisposition("file", f.name)}}

	if f.mediaType != "" {
		header.Set("Content-Type", f.mediaType)
	}

	part, err := writer.CreatePart(header)
	if err != nil {
		return form{}, err
	}

	_, err = part.Write([]byte(f.content))
	err = errors.Join(err, writer.WriteField("outcome", outcome), writer.Close())

	return form{writer.FormDataContentType(), body.String()}, err
}
