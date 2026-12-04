package config

import (
	"fmt"
	"regexp"
	"strings"
)

// AssetsConfig names a directory of files, such as images, fonts and
// stylesheets, that the service serves beside its pages, so the HTML in a
// page's files can use them without another server. Left out, the service
// serves no files.
type AssetsConfig struct {
	// Directory holds the files. Everything in it is public.
	Directory string `yaml:"directory"`
	// URLPath is where the files are served: with /assets, the file
	// logo.png is at /assets/logo.png. A config may leave out the slash
	// at the start or add one at the end; Complete() stores it with the
	// first and without the second.
	URLPath string `yaml:"url_path"`
}

const defaultAssetsURLPath = "/assets"

// assetsURLPath matches one or more path segments of letters, digits,
// dots, dashes and underscores, each after a slash. The path is used as
// written to match requests, so it holds nothing a browser would encode.
var assetsURLPath = regexp.MustCompile(`^(/[A-Za-z0-9._-]+)+$`)

// completeAssets checks the keys and gives url_path its default. Whether
// the directory exists is checked where the files are served (see package
// signup), so show-config needs only the config.
func (c *Config) completeAssets() error {
	a := &c.Page.Assets
	if a.Directory == "" {
		if a.URLPath != "" {
			return fmt.Errorf("page.assets.url_path is set, but page.assets.directory, which holds the files to serve there, is not")
		}
		return nil
	}
	if a.URLPath == "" {
		a.URLPath = defaultAssetsURLPath
	}
	// public, public/ and /public/ all mean /public, the form the rest of
	// the service uses.
	written := a.URLPath
	a.URLPath = strings.TrimSuffix(a.URLPath, "/")
	if !strings.HasPrefix(a.URLPath, "/") {
		a.URLPath = "/" + a.URLPath
	}
	if !assetsURLPath.MatchString(a.URLPath) {
		return fmt.Errorf("page.assets.url_path: '%s' is not a path to serve files at; a path is one or more names of letters, digits, dots, dashes and underscores, with slashes between, such as /assets", written)
	}
	for _, segment := range strings.Split(a.URLPath[1:], "/") {
		if segment == "." || segment == ".." {
			return fmt.Errorf("page.assets.url_path: '%s' has the segment '%s', which a browser removes from an address", a.URLPath, segment)
		}
	}
	// The service's own addresses: the pages are at /, which the pattern
	// already refuses, and /health answers the health command.
	if a.URLPath == "/health" || strings.HasPrefix(a.URLPath, "/health/") {
		return fmt.Errorf("page.assets.url_path: '%s' is taken by the service's own /health", a.URLPath)
	}
	return nil
}
