package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MadReasonable/lldap-self-service/internal/config"
	"github.com/MadReasonable/lldap-self-service/internal/testkit"
)

const formConfig = testkit.LLDAPConfig + "  ldap_url: ldap://127.0.0.1:3890\npassword:\n  method: form\n"

// The pieces with built-in text a config can show get it, and a tab's
// title follows the heading unless the heading is a file.
func TestPageDefaults(t *testing.T) {
	cfg := testkit.Config(t, "")
	s, c := cfg.Page.Signup, cfg.Page.Confirmation
	if s.Title != "Sign up" || s.BrowserTitle != "Sign up" || s.Button != "Sign up" || s.ButtonBusy != "Creating your account..." {
		t.Errorf("signup page defaults: %+v", s)
	}
	if s.RepeatPassword != "" {
		t.Errorf("repeat_password defaults to '%s' without a password field", s.RepeatPassword)
	}
	if c.Title != "Account created" || c.BrowserTitle != "Account created" {
		t.Errorf("confirmation page defaults: %+v", c)
	}

	cfg, err := config.Parse([]byte(formConfig + "page:\n  signup:\n    title: Join us\n  signup_confirmation:\n    title_file: done.html\n"))
	if err != nil {
		t.Fatal(err)
	}
	s, c = cfg.Page.Signup, cfg.Page.Confirmation
	if s.BrowserTitle != "Join us" || s.RepeatPassword != "Repeat password" {
		t.Errorf("signup page: %+v", s)
	}
	if c.Title != "" || c.BrowserTitle != "Account created" {
		t.Errorf("with title_file, title '%s' and browser_title '%s', want no title and the built-in tab title", c.Title, c.BrowserTitle)
	}
}

func TestPageRefusals(t *testing.T) {
	for _, tc := range []struct{ config, want string }{
		{testkit.BaseConfig + "page:\n  signup:\n    repeat_password: Again\n", "only password.method form"},
		{testkit.LLDAPConfig + "password:\n  method: lldap\npage:\n  signup:\n    signin_file: in.html\n", "login_url is not set"},
		{testkit.BaseConfig + "title: Join us\n", "title"},
	} {
		if _, err := config.Parse([]byte(tc.config)); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("config ending %q: %v, want an error with %q", tc.config[len(tc.config)-30:], err, tc.want)
		}
	}
}

// Every piece takes its text or its file, on either page, and is refused
// with both, by an error that names the two keys: a file never silently
// overrides text, or text a file.
func TestPieceTakesTextOrAFile(t *testing.T) {
	base := formConfig + "login_url: https://home.example.com\n"
	for page, pieces := range map[string][]string{
		"signup":              {"title", "header", "intro", "button", "button_busy", "repeat_password", "signin", "footer"},
		"signup_confirmation": {"title", "header", "message", "footer"},
	} {
		for _, piece := range pieces {
			key := "page." + page + "." + piece
			section := "page:\n  " + page + ":\n"
			text := "    " + piece + ": Some text\n"
			file := "    " + piece + "_file: /etc/lldap-self-service/piece.html\n"

			for _, one := range []string{text, file} {
				cfg, err := config.Parse([]byte(base + section + one))
				if err != nil {
					t.Errorf("%s alone: %v", strings.TrimSpace(one), err)
					continue
				}
				got := cfg.Piece(key)
				if (got.Text != "") == (got.File != "") {
					t.Errorf("%s alone: the piece is %+v, want text or a file", strings.TrimSpace(one), got)
				}
			}

			// In either order, since neither key is the one that wins.
			for _, both := range []string{text + file, file + text} {
				_, err := config.Parse([]byte(base + section + both))
				want := key + " and " + key + "_file are both set"
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("%s with both: %v, want an error with %q", key, err, want)
				}
			}
		}
	}

	// A tab shows only text, so browser_title has no file to conflict with.
	for _, page := range []string{"signup", "signup_confirmation"} {
		_, err := config.Parse([]byte(base + "page:\n  " + page + ":\n    browser_title_file: tab.html\n"))
		if err == nil || !strings.Contains(err.Error(), "browser_title_file") {
			t.Errorf("%s: browser_title_file: %v, want it refused as an unknown key", page, err)
		}
	}
}

// A text file's path is relative to the config file, like the
// certificate's.
func TestPageFilesAreRelativeToTheConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	text := testkit.BaseConfig + "page:\n  signup:\n    header_file: text/header.html\n    footer_file: /srv/footer.html\n"
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := cfg.Piece("page.signup.header").File, filepath.Join(dir, "text/header.html"); got != want {
		t.Errorf("header_file is '%s', want '%s'", got, want)
	}
	if got := cfg.Piece("page.signup.footer").File; got != "/srv/footer.html" {
		t.Errorf("footer_file is '%s', want it unchanged", got)
	}
}
