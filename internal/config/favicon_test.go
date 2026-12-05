package config_test

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/MadReasonable/lldap-self-service/internal/config"
	"github.com/MadReasonable/lldap-self-service/internal/testkit"
)

// With no page.favicon the list is empty; an entry keeps its file and its
// sizes as written.
func TestFaviconAsWritten(t *testing.T) {
	if icons := testkit.Config(t, "").Page.Favicon; len(icons) != 0 {
		t.Errorf("with no page.favicon: %+v, want none", icons)
	}
	icons := testkit.Config(t, "page:\n  favicon:\n    - file: /srv/favicon.ico\n      sizes: [16x16, 32X32, 48x24, any]\n").Page.Favicon
	want := []config.FaviconConfig{{File: "/srv/favicon.ico", Sizes: []string{"16x16", "32X32", "48x24", "any"}}}
	if !reflect.DeepEqual(icons, want) {
		t.Errorf("page.favicon is %+v, want %+v", icons, want)
	}
}

// Each error names the key, and says what is wrong with it.
func TestFaviconErrors(t *testing.T) {
	for _, tc := range []struct{ page, want string }{
		{"favicon:\n    - file: /srv/a.ico\n    - file: /srv/b.png", "page.favicon lists 2 icons"},
		{"favicon:\n    - sizes: [16x16]", "page.favicon entry 1 has no file"},
		{"favicon:\n    - file: /srv/a.ico\n      sizes: ['16']", "page.favicon entry 1: '16' is not a size"},
		{"favicon:\n    - file: /srv/a.ico\n      sizes: [016x16]", "page.favicon entry 1: '016x16' is not a size"},
		{"favicon:\n    - file: /srv/a.ico\n      sizes: [0x0]", "page.favicon entry 1: '0x0' is not a size"},
		{"favicon:\n    - file: /srv/a.ico\n      sizes: [16x16, 16X16]", "page.favicon entry 1: size '16X16' is already in the list"},
		{"sources:\n    images: ['https://cdn.example.com']\n  favicon:\n    - file: /srv/a.ico", "page.sources.images does not list self"},
		{"sources:\n    images: []\n  favicon:\n    - file: /srv/a.ico", "page.sources.images does not list self"},
	} {
		_, err := config.Parse([]byte(testkit.BaseConfig + "page:\n  " + tc.page + "\n"))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%q: error %v, want one saying %q", tc.page, err, tc.want)
		}
	}
}

// The file is relative to the config file, like the stylesheet.
func TestFaviconFileIsRelativeToTheConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte(testkit.BaseConfig+"page:\n  favicon:\n    - file: favicon.ico\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := cfg.Page.Favicon[0].File, filepath.Join(dir, "favicon.ico"); got != want {
		t.Errorf("file is '%s', want '%s'", got, want)
	}
}
