package signup

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MadReasonable/lldap-self-service/internal/testkit"
)

// assetsDir is a directory of files as an installer might leave one: a
// stylesheet, an image in a folder, a file of a type the service does not
// know, an editor's swap file, and a link that leads outside.
func assetsDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "secret.css")
	for name, content := range map[string]string{
		filepath.Join(dir, "site.css"):           "body { color: red; }",
		filepath.Join(dir, "img", "logo.svg"):    "<svg xmlns='http://www.w3.org/2000/svg'/>",
		filepath.Join(dir, "page.html"):          "<script>alert(1)</script>",
		filepath.Join(dir, ".site.css.swp"):      "swap",
		filepath.Join(dir, ".git", "config"):     "private",
		filepath.Join(dir, "img", ".hidden.png"): "hidden",
		outside:                                  "outside",
	} {
		if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outside, filepath.Join(dir, "leak.css")); err != nil {
		t.Fatal(err)
	}
	return dir
}

func request(s *Signup, method, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, httptest.NewRequest(method, path, nil))
	return w
}

// A file in the directory is served at url_path with the type its name
// says, and with the headers that keep it from being run as a script or
// as a page with scripts.
func TestAssetsServeFiles(t *testing.T) {
	s, _, _ := newTestSignup(t, "page:\n  assets:\n    directory: "+assetsDir(t)+"\n    url_path: /public\n")
	for _, tc := range []struct{ path, contentType, body string }{
		{"/public/site.css", "text/css; charset=utf-8", "body { color: red; }"},
		{"/public/img/logo.svg", "image/svg+xml", "<svg xmlns='http://www.w3.org/2000/svg'/>"},
		{"/public/page.html", "application/octet-stream", "<script>alert(1)</script>"},
	} {
		w := request(s, http.MethodGet, tc.path)
		if w.Code != http.StatusOK || w.Body.String() != tc.body {
			t.Errorf("%s: status %d, body %q", tc.path, w.Code, w.Body.String())
		}
		h := w.Header()
		if h.Get("Content-Type") != tc.contentType || h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Content-Security-Policy") != assetPolicy {
			t.Errorf("%s: headers %v", tc.path, h)
		}
	}
	if w := request(s, http.MethodHead, "/public/site.css"); w.Code != http.StatusOK || w.Body.Len() != 0 {
		t.Errorf("HEAD: status %d with %d bytes of body", w.Code, w.Body.Len())
	}
	if w := request(s, http.MethodGet, "/"); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "<form") {
		t.Errorf("the form is no longer at /: status %d", w.Code)
	}
}

// Nothing but a regular, visible file inside the directory is served: no
// listing of a directory, no file whose name starts with a dot, nothing
// reached through .. or a link that leads outside, and no file under the
// default path when the config gives another.
func TestAssetsServeNothingElse(t *testing.T) {
	s, _, _ := newTestSignup(t, "page:\n  assets:\n    directory: "+assetsDir(t)+"\n    url_path: /public\n")
	for _, path := range []string{
		"/public/", "/public/img", "/public/img/", "/public/missing.css",
		"/public/.site.css.swp", "/public/.git/config", "/public/img/.hidden.png",
		"/public/leak.css", "/public/%2e%2e/site.css", "/public/img/%2e%2e/%2e%2e/etc/passwd",
		"/assets/site.css", "/site.css",
	} {
		if w := request(s, http.MethodGet, path); w.Code == http.StatusOK {
			t.Errorf("%s: served, with body %q", path, w.Body.String())
		}
	}
	if w := request(s, http.MethodPost, "/public/site.css"); w.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST to a file: status %d, want %d", w.Code, http.StatusMethodNotAllowed)
	}
}

// With no directory in the config, the service serves no files.
func TestAssetsOffByDefault(t *testing.T) {
	s, _, _ := newTestSignup(t, "")
	if w := request(s, http.MethodGet, "/assets/site.css"); w.Code != http.StatusNotFound {
		t.Errorf("status %d, want %d", w.Code, http.StatusNotFound)
	}
}

// A directory that is missing, or is a file, is a wrong config, so the
// service does not start with it.
func TestAssetsDirectoryMustExist(t *testing.T) {
	file := filepath.Join(t.TempDir(), "assets")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ dir, want string }{
		{filepath.Join(t.TempDir(), "missing"), "no such file or directory"},
		{file, "is not a directory"},
	} {
		cfg := testkit.Config(t, "page:\n  assets:\n    directory: "+tc.dir+"\n")
		_, err := New(cfg, testkit.NewDirectory(), &testkit.Step{}, testkit.DiscardLog())
		if err == nil || !strings.Contains(err.Error(), "page.assets.directory") || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error %v, want one naming page.assets.directory and saying %q", tc.dir, err, tc.want)
		}
	}
}
