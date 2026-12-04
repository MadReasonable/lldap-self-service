package config

import (
	"fmt"
	"regexp"
)

// SourcesConfig lists where the pages may load images, fonts and
// stylesheets from, one list per kind. The service sends the lists to the
// browser as the page's Content-Security-Policy (see package signup), and
// the browser refuses a load from anywhere else. Scripts have no list: the
// page runs its own one script and no other.
//
// A list left out is [self]. An empty list allows no source of that kind.
type SourcesConfig struct {
	Images      []string `yaml:"images"`
	Fonts       []string `yaml:"fonts"`
	Stylesheets []string `yaml:"stylesheets"`
}

// The words a list of sources can hold besides an origin.
const (
	// SourceSelf is the address the page itself was loaded from: its
	// scheme, host and port.
	SourceSelf = "self"
	// SourceData is a data: URL, the bytes written where the URL would
	// be, as a stylesheet often embeds a small image. It loads from
	// nowhere, so it is allowed for images and fonts; a stylesheet has no
	// use for it, because the page's own inline styles are always allowed.
	SourceData = "data"
)

// origin matches a scheme, a host and an optional port, with nothing
// after: what a browser compares a load's address to. The policy is sent
// as a header with the sources in it, so nothing else may pass, least of
// all a space, a quote or a semicolon.
var origin = regexp.MustCompile(`^https?://([A-Za-z0-9-]+(\.[A-Za-z0-9-]+)*|\[[0-9A-Fa-f:.]+\])(:[0-9]{1,5})?$`)

// completeSources checks each list and gives a list left out its default.
func (c *Config) completeSources() error {
	s := &c.Page.Sources
	for _, l := range []struct {
		name string
		list *[]string
		data bool
	}{
		{"images", &s.Images, true},
		{"fonts", &s.Fonts, true},
		{"stylesheets", &s.Stylesheets, false},
	} {
		if *l.list == nil {
			*l.list = []string{SourceSelf}
			continue
		}
		for _, source := range *l.list {
			switch {
			case source == SourceSelf, origin.MatchString(source):
			case source == SourceData && l.data:
			case source == SourceData:
				return fmt.Errorf("page.sources.%s: 'data' is for images and fonts; the pages' own inline styles are always allowed", l.name)
			default:
				return fmt.Errorf("page.sources.%s: '%s' is not a source; a source is self, data, or an origin such as https://cdn.example.com, with no path after it", l.name, source)
			}
		}
	}
	return nil
}
