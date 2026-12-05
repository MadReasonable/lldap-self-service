package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MadReasonable/lldap-self-service/internal/config"
	"github.com/MadReasonable/lldap-self-service/internal/testkit"
)

// With no stylesheet both keys are empty; with one, mode is merge unless
// the config says replace.
func TestStylesheetDefaults(t *testing.T) {
	if s := testkit.Config(t, "").Page.Stylesheet; s.File != "" || s.Mode != "" {
		t.Errorf("with no page.stylesheet: %+v, want it empty", s)
	}
	if s := testkit.Config(t, "page:\n  stylesheet:\n    file: /srv/style.css\n").Page.Stylesheet; s.Mode != config.StylesheetMerge {
		t.Errorf("mode defaults to '%s', want merge", s.Mode)
	}
	if s := testkit.Config(t, "page:\n  stylesheet:\n    file: /srv/style.css\n    mode: replace\n").Page.Stylesheet; s.Mode != config.StylesheetReplace {
		t.Errorf("mode is '%s', want replace", s.Mode)
	}
}

// A mode with no file does nothing, and a mode that is neither of the two
// is a mistake; each is an error that names its key.
func TestStylesheetErrors(t *testing.T) {
	for _, tc := range []struct{ stylesheet, want string }{
		{"mode: replace", "page.stylesheet.file"},
		{"file: /srv/style.css\n    mode: Replace", "'Replace' is not a mode"},
		{"file: /srv/style.css\n    mode: append", "'append' is not a mode"},
	} {
		_, err := config.Parse([]byte(testkit.BaseConfig + "page:\n  stylesheet:\n    " + tc.stylesheet + "\n"))
		if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "page.stylesheet.mode") {
			t.Errorf("%q: error %v, want one about page.stylesheet.mode saying %q", tc.stylesheet, err, tc.want)
		}
	}
}

// The file is relative to the config file, like the page's text files.
func TestStylesheetFileIsRelativeToTheConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte(testkit.BaseConfig+"page:\n  stylesheet:\n    file: style.css\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := cfg.Page.Stylesheet.File, filepath.Join(dir, "style.css"); got != want {
		t.Errorf("file is '%s', want '%s'", got, want)
	}
}
