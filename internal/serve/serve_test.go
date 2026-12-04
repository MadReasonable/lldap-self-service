package serve

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MadReasonable/lldap-self-service/internal/testkit"
)

// freeAddr is a loopback address with a port nothing listens on.
func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().String()
}

// site is a config file in a folder of its own, with a password file and a
// certificate beside it. Its LLDAP answers nowhere, which serving the form
// page never needs.
type site struct {
	t                    *testing.T
	dir, path, cert, key string
}

func newSite(t *testing.T) *site {
	s := &site{t: t, dir: t.TempDir()}
	s.path = filepath.Join(s.dir, "config.yaml")
	s.cert, s.key = testkit.Certificate(t)
	if err := os.WriteFile(filepath.Join(s.dir, "lldap-password"), []byte("secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return s
}

// write writes the config file: the LLDAP section, the method none, and
// extra.
func (s *site) write(extra string) {
	s.t.Helper()
	text := "lldap:\n  url: http://127.0.0.1:1\n  username: signup\n  password_file: " + filepath.Join(s.dir, "lldap-password") +
		"\npassword:\n  method: none\n" + extra
	if err := os.WriteFile(s.path, []byte(text), 0o600); err != nil {
		s.t.Fatal(err)
	}
}

func (s *site) tls(serve, listen string) string {
	text := "tls:\n  cert: " + s.cert + "\n  key: " + s.key + "\n  serve: " + serve + "\n"
	if listen != "" {
		text += "  listen: " + listen + "\n"
	}
	return text
}

// start builds the service and runs it until the test ends, once it
// accepts connections on every address.
func (s *site) start() *Service {
	s.t.Helper()
	in, err := Build(s.path, testkit.DiscardLog())
	if err != nil {
		s.t.Fatal(err)
	}
	svc := New(s.path, in, testkit.DiscardLog())
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- svc.Run(ctx, "test") }()
	s.t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			s.t.Errorf("Run: %v", err)
		}
	})
	for _, addr := range []string{svc.main, svc.https} {
		if addr == "" {
			continue
		}
		deadline := time.Now().Add(5 * time.Second)
		for {
			c, err := net.Dial("tcp", addr)
			if err == nil {
				c.Close()
				break
			}
			if time.Now().After(deadline) {
				s.t.Fatalf("%s did not open: %v", addr, err)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	return svc
}

// noRedirect is a client that trusts any certificate and follows no
// redirect, so a test sees each answer as it comes.
var noRedirect = &http.Client{
	Transport:     &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	Timeout:       5 * time.Second,
}

// get returns the status, the Location header and the page's title.
func get(t *testing.T, url string) (int, string, string) {
	t.Helper()
	resp, err := noRedirect.Get(url)
	if err != nil {
		t.Fatalf("%s: %v", url, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	title := ""
	if _, after, ok := strings.Cut(string(body), "<title>"); ok {
		title, _, _ = strings.Cut(after, "</title>")
	}
	return resp.StatusCode, resp.Header.Get("Location"), title
}

// One port serves the form over plain HTTP and HTTPS alike.
func TestServeBothOnOnePort(t *testing.T) {
	s := newSite(t)
	addr := freeAddr(t)
	s.write("listen: " + addr + "\n" + s.tls("both", ""))
	s.start()
	for _, scheme := range []string{"http", "https"} {
		if code, _, title := get(t, scheme+"://"+addr+"/"); code != http.StatusOK || title != "Sign up" {
			t.Errorf("%s: status %d, title '%s'", scheme, code, title)
		}
	}
}

// With tls.serve https, a plain request is redirected to HTTPS on the same
// port, with 308, so a signup's POST stays a POST.
func TestServeHTTPSOnly(t *testing.T) {
	s := newSite(t)
	addr := freeAddr(t)
	s.write("listen: " + addr + "\n" + s.tls("https", ""))
	s.start()
	_, port, _ := net.SplitHostPort(addr)
	if code, location, _ := get(t, "http://"+addr+"/?x=1"); code != http.StatusPermanentRedirect || location != "https://127.0.0.1:"+port+"/?x=1" {
		t.Errorf("plain: status %d, location '%s'", code, location)
	}
	if code, _, title := get(t, "https://"+addr+"/"); code != http.StatusOK || title != "Sign up" {
		t.Errorf("https: status %d, title '%s'", code, title)
	}
}

// tls.listen gives HTTPS an address of its own: listen stays plain HTTP,
// and refuses a TLS handshake, and a plain request to tls.listen is
// redirected to HTTPS there.
func TestServeHTTPSApart(t *testing.T) {
	s := newSite(t)
	main, secure := freeAddr(t), freeAddr(t)
	s.write("listen: " + main + "\n" + s.tls("both", secure))
	s.start()
	if code, _, title := get(t, "http://"+main+"/"); code != http.StatusOK || title != "Sign up" {
		t.Errorf("plain on listen: status %d, title '%s'", code, title)
	}
	if code, _, title := get(t, "https://"+secure+"/"); code != http.StatusOK || title != "Sign up" {
		t.Errorf("https on tls.listen: status %d, title '%s'", code, title)
	}
	if _, err := noRedirect.Get("https://" + main + "/"); err == nil {
		t.Error("listen accepted a TLS handshake, though HTTPS has an address of its own")
	}
	_, port, _ := net.SplitHostPort(secure)
	if code, location, _ := get(t, "http://"+secure+"/"); code != http.StatusPermanentRedirect || !strings.HasSuffix(location, ":"+port+"/") {
		t.Errorf("plain on tls.listen: status %d, location '%s'", code, location)
	}
}

// fingerprint is the SHA-256 of the certificate addr serves.
func fingerprint(t *testing.T, addr string) [32]byte {
	t.Helper()
	c, err := tls.Dial("tcp", addr, &tls.Config{InsecureSkipVerify: true})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	return sha256.Sum256(c.ConnectionState().PeerCertificates[0].Raw)
}

// A reload whose page text cannot be used keeps the running config: a
// piece given as both text and a file, a file that is missing, and a
// placeholder that names no value. Fixing the config then reloads.
func TestReloadKeepsTheConfigWhenPageTextIsWrong(t *testing.T) {
	s := newSite(t)
	addr := freeAddr(t)
	header := filepath.Join(s.dir, "header.html")
	if err := os.WriteFile(header, []byte("<b>Example</b>"), 0o600); err != nil {
		t.Fatal(err)
	}
	page := func(lines string) string { return "listen: " + addr + "\npage:\n  signup:\n" + lines }
	body := func() string {
		t.Helper()
		resp, err := noRedirect.Get("http://" + addr + "/")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(resp.Body)
		return string(data)
	}

	s.write(page("    title: Running\n    header: Plain header\n"))
	svc := s.start()
	for name, lines := range map[string]string{
		"text and a file":        "    title: Changed\n    header: Plain header\n    header_file: header.html\n",
		"a missing file":         "    title: Changed\n    header_file: missing.html\n",
		"a misspelt placeholder": "    title: Changed\n    header: \"{{.Usernme}}\"\n",
	} {
		s.write(page(lines))
		svc.Reload(context.Background())
		if got := body(); !strings.Contains(got, "<h1>Running</h1>") || !strings.Contains(got, "<header><p>Plain header</p></header>") {
			t.Errorf("after a reload with %s, the running page changed:\n%s", name, got)
		}
	}

	// With the text line gone, the file is the header.
	s.write(page("    title: Changed\n    header_file: header.html\n"))
	svc.Reload(context.Background())
	if got := body(); !strings.Contains(got, "<h1>Changed</h1>") || !strings.Contains(got, "<header><b>Example</b></header>") {
		t.Errorf("after a reload with the file alone, the page is:\n%s", got)
	}
}

// A reload applies a changed config, a renewed certificate included, to
// the next request; a config that fails to load leaves the running one in
// place.
func TestReload(t *testing.T) {
	s := newSite(t)
	addr := freeAddr(t)
	s.write("listen: " + addr + "\npage:\n  signup:\n    title: Before\n" + s.tls("both", ""))
	svc := s.start()
	before := fingerprint(t, addr)

	s.cert, s.key = testkit.Certificate(t)
	s.write("listen: " + addr + "\npage:\n  signup:\n    title: After\n" + s.tls("both", ""))
	svc.Reload(context.Background())
	if _, _, title := get(t, "http://"+addr+"/"); title != "After" {
		t.Errorf("after a reload, title '%s', want 'After'", title)
	}
	if fingerprint(t, addr) == before {
		t.Error("after a reload, the old certificate is still served")
	}

	s.write("listen: " + addr + "\npage:\n  signup:\n    title: Broken\nunknown_key: x\n")
	svc.Reload(context.Background())
	if _, _, title := get(t, "http://"+addr+"/"); title != "After" {
		t.Errorf("after a failed reload, title '%s', want the running config's 'After'", title)
	}
}
