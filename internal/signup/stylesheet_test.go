package signup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MadReasonable/lldap-self-service/internal/config"
	"github.com/MadReasonable/lldap-self-service/internal/testkit"
)

// stylesheetConfig is a config whose page.stylesheet.file holds css, with
// the mode given, or the default mode for "".
func stylesheetConfig(t *testing.T, css, mode string) *config.Config {
	t.Helper()
	path := filepath.Join(t.TempDir(), "style.css")
	if err := os.WriteFile(path, []byte(css), 0o600); err != nil {
		t.Fatal(err)
	}
	yaml := "page:\n  stylesheet:\n    file: " + path + "\n"
	if mode != "" {
		yaml += "    mode: " + mode + "\n"
	}
	return testkit.Config(t, yaml)
}

// The two parts of the page's own CSS, by a rule only that part has.
const (
	defaultsRule = "@layer defaults {"
	functionRule = "#signup-button.busy .spinner {"
)

// With no stylesheet the page has its own CSS and no third <style>.
func TestNoStylesheetByDefault(t *testing.T) {
	body := getForm(mustNew(t, testkit.Config(t, ""), testkit.NewDirectory(), &testkit.Step{}))
	wantAll(t, body, []string{defaultsRule, functionRule}, nil)
	if n := strings.Count(body, "<style>"); n != 2 {
		t.Errorf("the page has %d <style> elements, want 2", n)
	}
}

// With mode merge, the default, the stylesheet goes into both pages as
// written, after the page's own CSS, which is all still there.
func TestStylesheetMerge(t *testing.T) {
	const css = `main > h1 { color: #0a7; } .field .hint::before { content: "<&"; }`
	for _, mode := range []string{"", "merge"} {
		s := mustNew(t, stylesheetConfig(t, css, mode), testkit.NewDirectory(), &testkit.Step{})
		form := getForm(s)
		done := testkit.Post(s.Handler(), testkit.Form("alice", "alice@example.com"), nil).Body.String()
		for _, body := range []string{form, done} {
			wantAll(t, body, []string{defaultsRule, functionRule, "<style>\n" + css + "\n</style>"}, nil)
			if look, own := strings.Index(body, functionRule), strings.Index(body, css); own < look {
				t.Errorf("mode %q: the stylesheet is before the page's own CSS, so it would not win over it", mode)
			}
		}
		if !strings.Contains(done, `data-page="signup_confirmation"`) {
			t.Errorf("mode %q: the second page is not the confirmation page:\n%s", mode, done)
		}
	}
}

// With mode replace, the page leaves out its default styles and keeps the
// CSS it needs in order to work.
func TestStylesheetReplace(t *testing.T) {
	const css = `body { font-family: serif; }`
	s := mustNew(t, stylesheetConfig(t, css, "replace"), testkit.NewDirectory(), &testkit.Step{})
	form := getForm(s)
	done := testkit.Post(s.Handler(), testkit.Form("alice", "alice@example.com"), nil).Body.String()
	for _, body := range []string{form, done} {
		wantAll(t, body, []string{functionRule, "#email-in-use[open]", css}, []string{defaultsRule, "--accent-color", ".field .hint::before"})
	}
}

// A stylesheet that would end its <style> element, and so put HTML into
// the page, is an error from New, as is a file that cannot be read.
func TestStylesheetThatCannotGoIntoThePage(t *testing.T) {
	log := testkit.DiscardLog()
	for _, css := range []string{
		`body { color: red; } </style><script>alert(1)</script>`,
		`body { color: red; } </STYLE >`,
		`/* </Style */`,
	} {
		_, err := New(stylesheetConfig(t, css, ""), testkit.NewDirectory(), &testkit.Step{}, log)
		if err == nil || !strings.Contains(err.Error(), "page.stylesheet.file") || !strings.Contains(err.Error(), "would end the <style> element") {
			t.Errorf("%q: error %v, want one about page.stylesheet.file ending the <style> element", css, err)
		}
	}
	cfg := stylesheetConfig(t, "", "")
	cfg.Page.Stylesheet.File = filepath.Join(t.TempDir(), "missing.css")
	if _, err := New(cfg, testkit.NewDirectory(), &testkit.Step{}, log); err == nil || !strings.Contains(err.Error(), "page.stylesheet.file") {
		t.Errorf("a missing file: error %v, want one about page.stylesheet.file", err)
	}
}
