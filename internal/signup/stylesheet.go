package signup

import (
	"fmt"
	"html/template"
	"os"
	"regexp"

	"github.com/MadReasonable/lldap-self-service/internal/config"
)

// styleEnd matches the text that ends a <style> element, in any case. The
// stylesheet is put inside one as written, so a file holding it would end
// the element early and put whatever follows into the page as HTML.
var styleEnd = regexp.MustCompile(`(?i)</style`)

// loadStylesheet reads the file page.stylesheet.file names, or returns ""
// if the config names none. The CSS is the installer's own, like a file of
// page text, so it goes into the page as written.
func loadStylesheet(cfg *config.Config) (template.CSS, error) {
	file := cfg.Page.Stylesheet.File
	if file == "" {
		return "", nil
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return "", fmt.Errorf("page.stylesheet.file: %w", err)
	}
	if found := styleEnd.Find(data); found != nil {
		return "", fmt.Errorf("page.stylesheet.file: '%s' contains '%s', which would end the <style> element the page puts the stylesheet in; a stylesheet is CSS only, with no HTML around it", file, found)
	}
	return template.CSS(data), nil
}
