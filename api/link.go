package api

import (
	"regexp"
	"strings"
)

// Link is one link of the Link header, as RFC 8288 writes it.
type Link struct {
	Target    string
	Relations []string
}

// Links gives the links of the answer, with their relations in small letters.
func (a Answer) Links() []Link {
	link := regexp.MustCompile(`<([^>]*)>((?:\s*;\s*[^\s=;,]+(?:\s*=\s*(?:"[^"]*"|[^\s;,"]*))?)*)`)

	var links []Link

	for _, found := range link.FindAllStringSubmatch(strings.Join(a.Headers.Values("Link"), ", "), -1) {
		links = append(links, Link{Target: found[1], Relations: relations(found[2])})
	}

	return links
}

func relations(parameters string) []string {
	parameterWithValue := regexp.MustCompile(`;\s*([^\s=;,]+)\s*=\s*("[^"]*"|[^\s;,"]*)`)

	for _, parameter := range parameterWithValue.FindAllStringSubmatch(parameters, -1) {
		if strings.EqualFold(parameter[1], "rel") {
			return strings.Fields(strings.ToLower(strings.Trim(parameter[2], `"`)))
		}
	}

	return nil
}
