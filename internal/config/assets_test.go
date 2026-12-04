package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MadReasonable/lldap-self-service/internal/config"
	"github.com/MadReasonable/lldap-self-service/internal/testkit"
)

// With no directory the service serves no files, and url_path stays
// empty; with one, url_path is /assets unless the config gives another.
func TestAssetsDefaults(t *testing.T) {
	if a := testkit.Config(t, "").Page.Assets; a.Directory != "" || a.URLPath != "" {
		t.Errorf("with no page.assets: %+v, want it empty", a)
	}
	if a := testkit.Config(t, "page:\n  assets:\n    directory: /srv/assets\n").Page.Assets; a.URLPath != "/assets" {
		t.Errorf("url_path defaults to '%s', want /assets", a.URLPath)
	}
	if a := testkit.Config(t, "page:\n  assets:\n    directory: /srv/assets\n    url_path: /public/files\n").Page.Assets; a.URLPath != "/public/files" {
		t.Errorf("url_path is '%s', want /public/files", a.URLPath)
	}
}

// The slash at the start can be left out and one at the end added: each
// way of writing a path means the same one.
func TestAssetsURLPathIsTolerant(t *testing.T) {
	for _, written := range []string{"/public", "public", "public/", "/public/"} {
		a := testkit.Config(t, "page:\n  assets:\n    directory: /srv/assets\n    url_path: "+written+"\n").Page.Assets
		if a.URLPath != "/public" {
			t.Errorf("url_path '%s' became '%s', want /public", written, a.URLPath)
		}
	}
	if a := testkit.Config(t, "page:\n  assets:\n    directory: /srv/assets\n    url_path: public/files/\n").Page.Assets; a.URLPath != "/public/files" {
		t.Errorf("url_path 'public/files/' became '%s', want /public/files", a.URLPath)
	}
}

// url_path is matched against requests as written, so it is refused
// unless it is a plain path that no other address of the service uses;
// without a directory it is a key nothing uses.
func TestAssetsRefusals(t *testing.T) {
	for _, tc := range []struct{ assets, want string }{
		{"url_path: /public", "page.assets.directory"},
		{"directory: /srv/assets\n    url_path: /", "'/' is not a path"},
		{"directory: /srv/assets\n    url_path: //public", "is not a path"},
		{"directory: /srv/assets\n    url_path: public//", "'public//' is not a path"},
		{"directory: /srv/assets\n    url_path: health/", "/health"},
		{"directory: /srv/assets\n    url_path: '/my files'", "is not a path"},
		{"directory: /srv/assets\n    url_path: '/a?b'", "is not a path"},
		{"directory: /srv/assets\n    url_path: /a/../b", "a browser removes"},
		{"directory: /srv/assets\n    url_path: /health", "/health"},
		{"directory: /srv/assets\n    url_path: /health/files", "/health"},
	} {
		_, err := config.Parse([]byte(testkit.BaseConfig + "page:\n  assets:\n    " + tc.assets + "\n"))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%q: error %v, want one saying %q", tc.assets, err, tc.want)
		}
	}
}

// The directory is relative to the config file, like the page's text
// files and the certificate.
func TestAssetsDirectoryIsRelativeToTheConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte(testkit.BaseConfig+"page:\n  assets:\n    directory: assets\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := cfg.Page.Assets.Directory, filepath.Join(dir, "assets"); got != want {
		t.Errorf("directory is '%s', want '%s'", got, want)
	}
}
