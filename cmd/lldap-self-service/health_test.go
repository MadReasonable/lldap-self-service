package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MadReasonable/lldap-self-service/internal/signup"
	"github.com/MadReasonable/lldap-self-service/internal/testkit"
)

// An address that listens everywhere is reached through loopback.
func TestHealthURL(t *testing.T) {
	for listen, want := range map[string]string{
		"127.0.0.1:8080": "http://127.0.0.1:8080/health",
		"0.0.0.0:8080":   "http://127.0.0.1:8080/health",
		":8080":          "http://127.0.0.1:8080/health",
		"[::]:8080":      "http://[::1]:8080/health",
		"10.0.0.5:9000":  "http://10.0.0.5:9000/health",
		"[fd00::5]:9000": "http://[fd00::5]:9000/health",
	} {
		if got, err := healthURL(listen, false); err != nil || got != want {
			t.Errorf("%s: '%s' (%v), want '%s'", listen, got, err, want)
		}
	}
	if _, err := healthURL("8080", false); err == nil || !strings.Contains(err.Error(), "listen '8080'") {
		t.Errorf("no port: %v, want an error naming the address", err)
	}
}

// form is the service's handler, which answers /health.
func form(t *testing.T) http.Handler {
	t.Helper()
	s, err := signup.New(testkit.Config(t, ""), testkit.NewDirectory(), &testkit.Step{}, testkit.DiscardLog())
	if err != nil {
		t.Fatal(err)
	}
	return s.Handler()
}

// health reads listen from the config and gets 200 from the service's own
// /health, without LLDAP; anything else answering there is a failure.
func TestHealth(t *testing.T) {
	srv := httptest.NewServer(form(t))
	defer srv.Close()
	path := filepath.Join(t.TempDir(), "config.yaml")
	write := func(listen string) {
		if err := os.WriteFile(path, []byte(testkit.BaseConfig+"listen: "+listen+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	write(srv.Listener.Addr().String())
	if err := health(context.Background(), path); err != nil {
		t.Errorf("the service: %v", err)
	}

	other := httptest.NewServer(http.NotFoundHandler())
	defer other.Close()
	write(other.Listener.Addr().String())
	if err := health(context.Background(), path); err == nil || !strings.Contains(err.Error(), "404") {
		t.Errorf("something else answering: %v, want the status", err)
	}
}

// Where the service serves HTTPS only, health checks over HTTPS, without
// checking the certificate, which doesn't cover the loopback address.
func TestHealthOverHTTPS(t *testing.T) {
	srv := httptest.NewTLSServer(form(t))
	defer srv.Close()
	path := filepath.Join(t.TempDir(), "config.yaml")
	text := testkit.BaseConfig + "listen: " + srv.Listener.Addr().String() + "\ntls:\n  cert: /unread/cert.pem\n  key: /unread/key.pem\n  serve: https\n"
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := health(context.Background(), path); err != nil {
		t.Errorf("health over HTTPS: %v", err)
	}
}
