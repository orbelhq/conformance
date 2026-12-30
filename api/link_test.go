package api

import (
	"net/http"
	"reflect"
	"testing"
)

func TestReadsTheLinksAsTheStandardWritesThem(t *testing.T) {
	t.Parallel()

	for header, expected := range map[string][]Link{
		`</a>; rel="deprecation"; type="text/html"`:       {{"/a", []string{"deprecation"}}},
		`</a>; title="b, c; rel=no"; Rel = "Next Sunset"`: {{"/a", []string{"next", "sunset"}}},
		`</a>; rel=next, </b?c=1,2>; rel="sunset-policy"`: {
			{"/a", []string{"next"}}, {"/b?c=1,2", []string{"sunset-policy"}},
		},
		`</a>; x-rel="deprecation"`: {{"/a", nil}},
		`</a>`:                      {{"/a", nil}},
		``:                          nil,
	} {
		links := Answer{Headers: http.Header{"Link": {header}}}.Links()
		if !reflect.DeepEqual(links, expected) {
			t.Errorf("%s gives %q, expected %q", header, links, expected)
		}
	}
}
