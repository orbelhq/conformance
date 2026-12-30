package metrics

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// lineReader knows the shape of a line in the text format of Prometheus.
type lineReader struct {
	line  *regexp.Regexp
	label *regexp.Regexp
}

func newLineReader() lineReader {
	const (
		blank  = `[ \t]*`
		label  = `[a-zA-Z_]\w*` + blank + `=` + blank + `"(?:[^"\\]|\\[\\"n])*"`
		comma  = blank + `,` + blank
		labels = `(?:\{` + blank + `((?:` + label + `(?:` + comma + label + `)*(?:` + comma + `)?)?)` + blank + `\})?`
		number = `[ \t]+(\S+)(?:[ \t]+-?\d+)?`
	)

	return lineReader{
		line:  regexp.MustCompile(`^([a-zA-Z_:][\w:]*)` + blank + labels + number + `$`),
		label: regexp.MustCompile(label),
	}
}

func (r lineReader) read(line string) (Series, error) {
	found := r.line.FindStringSubmatch(line)
	if found == nil {
		return Series{}, errors.New("not in the text format of Prometheus")
	}

	value, err := strconv.ParseFloat(found[3], 64)
	labels, wrong := r.readLabels(found[2])

	return Series{found[1], labels, value}, errors.Join(err, wrong)
}

func (r lineReader) readLabels(text string) (Labels, error) {
	labels := Labels{}

	for _, pair := range r.label.FindAllString(text, -1) {
		name, quoted, _ := strings.Cut(pair, "=")
		name = strings.TrimSpace(name)

		if _, isThere := labels[name]; isThere {
			return nil, fmt.Errorf("the label %s is there twice", name)
		}

		value, err := strconv.Unquote(strings.TrimSpace(quoted))
		if err != nil {
			return nil, err
		}

		labels[name] = value
	}

	return labels, nil
}
