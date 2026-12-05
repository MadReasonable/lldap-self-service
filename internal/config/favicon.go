package config

import (
	"fmt"
	"regexp"
	"strings"
)

// FaviconConfig is one icon the pages link to, which a browser shows in
// the tab and beside a bookmark. page.favicon is a list of them, so a
// config can offer icons of several sizes and a browser picks one; for
// now the list holds one icon. Left out, the pages link to no icon.
type FaviconConfig struct {
	// File is the image. It is read when serve starts and on each SIGHUP
	// (see package signup), not here, so show-config needs only the
	// config.
	File string `yaml:"file"`
	// Sizes are the sizes the file holds, which the page gives the browser
	// to choose an icon by: each <width>x<height> in pixels, such as
	// 32x32, or any, for an image that scales, such as an SVG. Left out,
	// the page gives none.
	Sizes []string `yaml:"sizes"`
}

// iconSize matches one size as HTML's sizes attribute takes it: two
// numbers with no leading zero and an x between them, or any, in any case.
var iconSize = regexp.MustCompile(`(?i)^([1-9][0-9]*x[1-9][0-9]*|any)$`)

// completeFavicon checks the list. A browser loads the icon from the
// service, as it loads an image, so the icon needs self in
// page.sources.images; it runs after completeSources, which gives that
// list its default.
func (c *Config) completeFavicon() error {
	icons := c.Page.Favicon
	if len(icons) == 0 {
		return nil
	}
	if len(icons) > 1 {
		return fmt.Errorf("page.favicon lists %d icons, and this version supports one; list one file, such as an .ico that holds several sizes", len(icons))
	}
	for i, icon := range icons {
		where := fmt.Sprintf("page.favicon entry %d", i+1)
		if icon.File == "" {
			return fmt.Errorf("%s has no file; name the image to serve, such as 'file: favicon.ico'", where)
		}
		seen := map[string]bool{}
		for _, size := range icon.Sizes {
			if !iconSize.MatchString(size) {
				return fmt.Errorf("%s: '%s' is not a size; a size is <width>x<height> in pixels, such as 32x32, or any, for an image that scales", where, size)
			}
			if seen[strings.ToLower(size)] {
				return fmt.Errorf("%s: size '%s' is already in the list", where, size)
			}
			seen[strings.ToLower(size)] = true
		}
	}
	for _, source := range c.Page.Sources.Images {
		if source == SourceSelf {
			return nil
		}
	}
	return fmt.Errorf("page.favicon is set, but page.sources.images does not list self, so the browser would not load the icon from the service; add self to the list")
}
