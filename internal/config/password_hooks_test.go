package config_test

import (
	"strings"
	"testing"
	"time"

	"github.com/MadReasonable/lldap-self-service/internal/config"
	"github.com/MadReasonable/lldap-self-service/internal/testkit"
)

import ()

// The password step's and the hooks' config.

func TestPasswordConfigErrors(t *testing.T) {
	for name, tc := range map[string]struct{ yaml, err string }{
		"no method":           {"", "password.method is required"},
		"unknown method":      {"password:\n  method: email\n", "password.method is 'email'"},
		"authelia, no url":    {"password:\n  method: authelia\n", "set authelia.url, or login_url"},
		"authelia, bad url":   {"password:\n  method: authelia\nauthelia:\n  url: auth.example.com\n", "authelia.url 'auth.example.com' is not"},
		"lldap, authelia url": {"password:\n  method: lldap\nauthelia:\n  url: https://login.example.com\n", "set login_url"},
		"command, none given": {"password:\n  method: command\n", "password.command is required"},
		"command, a string":   {"password:\n  method: command\n  command: /usr/local/bin/x\n", "into []string"},
		"command, wrong method": {
			"password:\n  method: lldap\n  command: [/usr/local/bin/x]\n", "password.command and password.timeout are for password.method command",
		},
		"timeout, wrong method": {"password:\n  method: none\n  timeout: 5s\n", "are for password.method command"},
		"on_failure with none":  {"password:\n  method: none\n  on_failure: keep\n", "none cannot fail"},
		"bad on_failure":        {"password:\n  method: lldap\n  on_failure: retry\n", "use undo or keep"},
		"bad login_url":         {"password:\n  method: none\nlogin_url: login.example.com\n", "login_url"},
		"form, no ldap_url":     {"password:\n  method: form\n", "needs lldap.ldap_url"},
		"form, http ldap_url":   {"  ldap_url: http://127.0.0.1:17170\npassword:\n  method: form\n", "not an ldap or ldaps URL"},
		"form, ldap_url path":   {"  ldap_url: ldap://127.0.0.1:3890/dc=example\npassword:\n  method: form\n", "not an ldap or ldaps URL"},
		"ldap_url, not form":    {"  ldap_url: ldap://127.0.0.1:3890\npassword:\n  method: lldap\n", "lldap.ldap_url is for password.method form"},
		"form, no password field": {
			"  ldap_url: ldap://127.0.0.1:3890\npassword:\n  method: form\nsignup:\n  form:\n    - field: user_id\n    - field: mail\n",
			"signup.form has no 'password' field",
		},
		"form, optional password": {
			"  ldap_url: ldap://127.0.0.1:3890\npassword:\n  method: form\nsignup:\n  form:\n    - field: user_id\n    - field: mail\n    - field: password\n      required: false\n",
			"'password' cannot be optional",
		},
		"password field, not form": {
			"password:\n  method: lldap\nsignup:\n  form:\n    - field: user_id\n    - field: mail\n    - field: password\n",
			"field 'password' is for password.method form, not 'lldap'",
		},
	} {
		_, err := config.Parse([]byte(testkit.LLDAPConfig + tc.yaml))
		if err == nil || !strings.Contains(err.Error(), tc.err) {
			t.Errorf("%s: err = %v, want one containing '%s'", name, err, tc.err)
		}
	}
}

func TestPasswordConfigDefaults(t *testing.T) {
	cfg := testkit.Config(t, "")
	if cfg.LoginURL != "https://login.example.com" || cfg.Password.OnFailure != config.OnFailureUndo {
		t.Errorf("authelia: login_url '%s', on_failure '%s'; want Authelia's address and undo", cfg.LoginURL, cfg.Password.OnFailure)
	}
	cfg, err := config.Parse([]byte(testkit.LLDAPConfig + "password:\n  method: command\n  command: [/usr/local/bin/x, --new]\n"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.LoginURL != "" || time.Duration(cfg.Password.Timeout) != config.DefaultCommandTimeout || len(cfg.Password.Argv) != 2 {
		t.Errorf("command: login_url '%s', timeout %s, argv %v; want no link, the default timeout, and both arguments",
			cfg.LoginURL, time.Duration(cfg.Password.Timeout), cfg.Password.Argv)
	}
}

// With the authelia method, either address fills in for the other: the
// link defaults to Authelia's address, and Authelia's address to the link
// without the query that says where to go after signing in. A path is
// kept, for an Authelia served under one.
func TestAutheliaAddresses(t *testing.T) {
	for _, tc := range []struct {
		name, yaml      string
		authelia, login string
	}{
		{"only authelia.url", "authelia:\n  url: https://auth.example.com/\n",
			"https://auth.example.com", "https://auth.example.com"},
		{"only login_url", "login_url: https://auth.example.com/?rd=https%3A%2F%2Fphotos.example.com%2F%3Fyear%3D2026#top\n",
			"https://auth.example.com", "https://auth.example.com/?rd=https%3A%2F%2Fphotos.example.com%2F%3Fyear%3D2026#top"},
		{"login_url under a path", "login_url: https://example.com/authelia/?rd=https%3A%2F%2Fphotos.example.com\n",
			"https://example.com/authelia", "https://example.com/authelia/?rd=https%3A%2F%2Fphotos.example.com"},
		{"both, the link elsewhere", "authelia:\n  url: https://auth.example.com\nlogin_url: https://home.example.com\n",
			"https://auth.example.com", "https://home.example.com"},
	} {
		cfg, err := config.Parse([]byte(testkit.LLDAPConfig + "password:\n  method: authelia\n" + tc.yaml))
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if cfg.Authelia.URL != tc.authelia || cfg.LoginURL != tc.login {
			t.Errorf("%s: authelia.url '%s', login_url '%s'; want '%s' and '%s'", tc.name, cfg.Authelia.URL, cfg.LoginURL, tc.authelia, tc.login)
		}
		// Complete runs again on a config changed in code, as the live
		// tests do, and must give the same result.
		if err := cfg.Complete(); err != nil || cfg.Authelia.URL != tc.authelia || cfg.LoginURL != tc.login {
			t.Errorf("%s: completed again: '%s', '%s' (%v)", tc.name, cfg.Authelia.URL, cfg.LoginURL, err)
		}
	}
}

func TestHookConfig(t *testing.T) {
	for name, tc := range map[string]struct{ yaml, err string }{
		"no command":              {"hooks:\n  signup:\n    pre:\n      timeout: 5s\n", "hooks.signup.pre.command is required"},
		"on_failure on pre":       {"hooks:\n  signup:\n    pre:\n      command: [/x]\n      on_failure: undo\n", "only hooks.signup.post takes it"},
		"on_failure on cleanup":   {"hooks:\n  cleanup:\n    post:\n      command: [/x]\n      on_failure: keep\n", "only hooks.signup.post takes it"},
		"bad on_failure on post":  {"hooks:\n  signup:\n    post:\n      command: [/x]\n      on_failure: never\n", "use undo or keep"},
		"unknown hook":            {"hooks:\n  signup:\n    during:\n      command: [/x]\n", "during"},
		"bad timeout":             {"hooks:\n  cleanup:\n    pre:\n      command: [/x]\n      timeout: soon\n", "not a positive duration"},
		"cleanup hook, no cmd":    {"hooks:\n  cleanup:\n    post: {}\n", "hooks.cleanup.post.command is required"},
		"signup post, empty argv": {"hooks:\n  signup:\n    post:\n      command: []\n", "hooks.signup.post.command is required"},
	} {
		_, err := config.Parse([]byte(testkit.BaseConfig + tc.yaml))
		if err == nil || !strings.Contains(err.Error(), tc.err) {
			t.Errorf("%s: err = %v, want one containing '%s'", name, err, tc.err)
		}
	}

	cfg := testkit.Config(t, "hooks:\n  signup:\n    post:\n      command: [/x]\n  cleanup:\n    pre:\n      command: [/y]\n")
	if cfg.Hooks.Signup.Post.OnFailure != config.OnFailureKeep || time.Duration(cfg.Hooks.Cleanup.Pre.Timeout) != config.DefaultCommandTimeout {
		t.Errorf("signup post on_failure '%s', cleanup pre timeout %s; want keep and the default", cfg.Hooks.Signup.Post.OnFailure, time.Duration(cfg.Hooks.Cleanup.Pre.Timeout))
	}
	if len(cfg.Commands()) != 1 {
		t.Errorf("commands() = %v, want the signup hook; the cleanup hook is ignored with cleanup off", cfg.Commands())
	}
}
