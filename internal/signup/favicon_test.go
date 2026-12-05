package signup

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MadReasonable/lldap-self-service/internal/config"
	"github.com/MadReasonable/lldap-self-service/internal/testkit"
)

// faviconConfig is a config whose page.favicon names a file called name,
// holding content, with the sizes line given, or none for "".
func faviconConfig(t *testing.T, name, content, sizes string) *config.Config {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	yaml := "page:\n  favicon:\n    - file: " + path + "\n"
	if sizes != "" {
		yaml += "      sizes: " + sizes + "\n"
	}
	return testkit.Config(t, yaml)
}

// The icon is served at /favicon.ico with the type its file name says,
// whatever that name is, and with the headers of a file from the assets
// directory.
func TestFaviconIsServed(t *testing.T) {
	for _, tc := range []struct{ name, contentType string }{
		{"favicon.ico", "image/x-icon"},
		{"icon.PNG", "image/png"},
		{"icon.svg", "image/svg+xml"},
	} {
		s := mustNew(t, faviconConfig(t, tc.name, "icon bytes", ""), testkit.NewDirectory(), &testkit.Step{})
		w := request(s, http.MethodGet, "/favicon.ico")
		if w.Code != http.StatusOK || w.Body.String() != "icon bytes" {
			t.Errorf("%s: status %d, body %q", tc.name, w.Code, w.Body.String())
		}
		h := w.Header()
		if h.Get("Content-Type") != tc.contentType || h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Content-Security-Policy") != assetPolicy {
			t.Errorf("%s: headers %v", tc.name, h)
		}
	}
}

// Both pages link to the icon relatively, so the link follows the pages
// behind a proxy at a path, with the sizes as the config lists them.
func TestFaviconIsLinked(t *testing.T) {
	for _, tc := range []struct{ sizes, link string }{
		{"", `<link rel="icon" href="favicon.ico">`},
		{"[16x16, 32x32, any]", `<link rel="icon" href="favicon.ico" sizes="16x16 32x32 any">`},
	} {
		s := mustNew(t, faviconConfig(t, "favicon.ico", "icon", tc.sizes), testkit.NewDirectory(), &testkit.Step{})
		form := getForm(s)
		done := testkit.Post(s.Handler(), testkit.Form("alice", "alice@example.com"), nil).Body.String()
		for _, body := range []string{form, done} {
			wantAll(t, body, []string{tc.link}, nil)
		}
		if !strings.Contains(done, `data-page="signup_confirmation"`) {
			t.Errorf("sizes %q: the second page is not the confirmation page:\n%s", tc.sizes, done)
		}
	}
}

// With no page.favicon the pages link to no icon, and /favicon.ico is not
// found.
func TestNoFaviconByDefault(t *testing.T) {
	s := mustNew(t, testkit.Config(t, ""), testkit.NewDirectory(), &testkit.Step{})
	wantAll(t, getForm(s), nil, []string{`rel="icon"`})
	if w := request(s, http.MethodGet, "/favicon.ico"); w.Code != http.StatusNotFound {
		t.Errorf("/favicon.ico: status %d, want 404", w.Code)
	}
}

// The file is read when the instance is built, so a file changed or
// removed afterwards changes nothing until a reload.
func TestFaviconIsReadOnce(t *testing.T) {
	cfg := faviconConfig(t, "favicon.ico", "first", "")
	s := mustNew(t, cfg, testkit.NewDirectory(), &testkit.Step{})
	if err := os.Remove(cfg.Page.Favicon[0].File); err != nil {
		t.Fatal(err)
	}
	if w := request(s, http.MethodGet, "/favicon.ico"); w.Code != http.StatusOK || w.Body.String() != "first" {
		t.Errorf("after the file was removed: status %d, body %q", w.Code, w.Body.String())
	}
}

// A file that is missing, is a directory, or is not an image the service
// serves stops New, naming the key.
func TestFaviconErrors(t *testing.T) {
	missing := testkit.Config(t, "page:\n  favicon:\n    - file: "+filepath.Join(t.TempDir(), "none.ico")+"\n")
	dir := filepath.Join(t.TempDir(), "icons.ico")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	directory := testkit.Config(t, "page:\n  favicon:\n    - file: "+dir+"\n")
	for name, tc := range map[string]struct {
		cfg  *config.Config
		want string
	}{
		"missing":    {missing, "no such file"},
		"directory":  {directory, "icons.ico' is not a file"},
		"stylesheet": {faviconConfig(t, "icon.css", "body {}", ""), "icon.css' is not an image the service serves"},
		"no ending":  {faviconConfig(t, "favicon", "icon", ""), ".avif, .gif, .ico, .jpeg, .jpg, .png, .svg, .webp"},
	} {
		_, err := New(tc.cfg, testkit.NewDirectory(), &testkit.Step{}, testkit.DiscardLog())
		if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "page.favicon") {
			t.Errorf("%s: error %v, want one about page.favicon saying %q", name, err, tc.want)
		}
	}
}
