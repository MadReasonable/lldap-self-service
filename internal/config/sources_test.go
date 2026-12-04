package config_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/MadReasonable/lldap-self-service/internal/config"
	"github.com/MadReasonable/lldap-self-service/internal/testkit"
)

// A list left out is [self]; a list given is kept as given, and an empty
// one stays empty, which allows no source.
func TestSourcesDefaults(t *testing.T) {
	s := testkit.Config(t, "").Page.Sources
	self := []string{"self"}
	if !reflect.DeepEqual(s.Images, self) || !reflect.DeepEqual(s.Fonts, self) || !reflect.DeepEqual(s.Stylesheets, self) {
		t.Errorf("defaults: %+v, want [self] for each", s)
	}

	s = testkit.Config(t, "page:\n  sources:\n    images: [self, data, 'https://cdn.example.com', 'http://10.0.0.5:8080']\n    fonts: []\n").Page.Sources
	if want := []string{"self", "data", "https://cdn.example.com", "http://10.0.0.5:8080"}; !reflect.DeepEqual(s.Images, want) {
		t.Errorf("images: %v, want %v", s.Images, want)
	}
	if s.Fonts == nil || len(s.Fonts) != 0 {
		t.Errorf("fonts: %#v, want an empty list", s.Fonts)
	}
	if !reflect.DeepEqual(s.Stylesheets, self) {
		t.Errorf("stylesheets: %v, want [self]", s.Stylesheets)
	}
}

// A source is self, data or an origin. The lists go into a header, so
// anything that could add to the header, or that a browser would not
// compare as an origin, is refused when the config is read.
func TestSourcesRefusals(t *testing.T) {
	for _, tc := range []struct{ list, source, want string }{
		{"images", "'*'", "is not a source"},
		{"images", "'https://*.example.com'", "is not a source"},
		{"images", "https://cdn.example.com/", "is not a source"},
		{"images", "https://cdn.example.com/img", "is not a source"},
		{"images", "cdn.example.com", "is not a source"},
		{"images", "ftp://cdn.example.com", "is not a source"},
		{"images", "'data:'", "is not a source"},
		{"images", "\"'self'\"", "is not a source"},
		{"images", "'https://a.example; script-src *'", "is not a source"},
		{"fonts", "'https://a.example https://b.example'", "is not a source"},
		{"fonts", "''", "is not a source"},
		{"stylesheets", "data", "'data' is for images and fonts"},
	} {
		_, err := config.Parse([]byte(testkit.BaseConfig + "page:\n  sources:\n    " + tc.list + ": [" + tc.source + "]\n"))
		if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "page.sources."+tc.list) {
			t.Errorf("%s: [%s]: error %v, want one naming the list and saying %q", tc.list, tc.source, err, tc.want)
		}
	}
	if _, err := config.Parse([]byte(testkit.BaseConfig + "page:\n  sources:\n    scripts: [self]\n")); err == nil {
		t.Error("page.sources.scripts was accepted; scripts have no list")
	}
}
