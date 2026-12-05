package config

import "fmt"

// StylesheetConfig names a file of CSS that the service puts into both
// pages, after their built-in CSS. Left out, the pages have only the
// built-in CSS.
type StylesheetConfig struct {
	// File is read when serve starts and on each SIGHUP (see package
	// signup), not here, so show-config needs only the config.
	File string `yaml:"file"`
	// Mode says what becomes of the pages' default styles: merge keeps
	// them, and the file's rules win over them; replace leaves them out,
	// so the file styles the pages from plain HTML.
	Mode string `yaml:"mode"`
}

// The values of page.stylesheet.mode.
const (
	StylesheetMerge   = "merge"
	StylesheetReplace = "replace"
)

// completeStylesheet checks the keys and gives mode its default.
func (c *Config) completeStylesheet() error {
	s := &c.Page.Stylesheet
	if s.File == "" {
		if s.Mode != "" {
			return fmt.Errorf("page.stylesheet.mode is set, but page.stylesheet.file, the stylesheet it applies to, is not")
		}
		return nil
	}
	switch s.Mode {
	case "":
		s.Mode = StylesheetMerge
	case StylesheetMerge, StylesheetReplace:
	default:
		return fmt.Errorf("page.stylesheet.mode: '%s' is not a mode; use '%s', to add the file to the pages' default styles, or '%s', to use it in place of them", s.Mode, StylesheetMerge, StylesheetReplace)
	}
	return nil
}
