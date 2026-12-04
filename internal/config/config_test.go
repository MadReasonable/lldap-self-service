package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MadReasonable/lldap-self-service/internal/config"
	"github.com/MadReasonable/lldap-self-service/internal/testkit"
)

func TestDefaults(t *testing.T) {
	cfg := testkit.Config(t, "")
	if cfg.Listen != "127.0.0.1:8080" || cfg.Page.Signup.Title != "Sign up" {
		t.Errorf("defaults not applied: %+v", cfg)
	}
	if cfg.Signup.TimeAttribute != "" {
		t.Errorf("signup.time_attribute defaults to '%s', want none", cfg.Signup.TimeAttribute)
	}
	if cfg.Cleanup.After.On() {
		t.Error("cleanup is on without cleanup.after")
	}
	if time.Duration(cfg.Limits.Window) != time.Hour || cfg.Limits.PerAddress != 3 || cfg.Limits.Total != 20 {
		t.Errorf("limits: %+v", cfg.Limits)
	}
}

func TestCleanupAfter(t *testing.T) {
	pending := "\n  pending:\n    if: [no-groups]\n"
	for _, tc := range []struct {
		value string
		on    bool
		want  time.Duration
		err   string
	}{
		{value: "168h", on: true, want: 168 * time.Hour},
		{value: "0"},
		{value: "-1"},
		{value: "-5m", err: "is negative"},
		{value: "7d", err: "not a duration"},
	} {
		extra := testkit.SignupTime + "cleanup:\n  after: " + tc.value
		if tc.on {
			extra += pending
		}
		cfg, err := config.Parse([]byte(testkit.BaseConfig + extra))
		if tc.err != "" {
			if err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Errorf("after %s: err = %v, want one containing '%s'", tc.value, err, tc.err)
			}
			continue
		}
		if err != nil {
			t.Errorf("after %s: %v", tc.value, err)
			continue
		}
		if cfg.Cleanup.After.On() != tc.on || time.Duration(cfg.Cleanup.After) != tc.want {
			t.Errorf("after %s: on=%v age=%v", tc.value, cfg.Cleanup.After.On(), time.Duration(cfg.Cleanup.After))
		}
	}
}

func TestConfigErrors(t *testing.T) {
	for name, tc := range map[string]struct{ yaml, err string }{
		"unknown key":          {"signup:\n  grups: [a]\n", "grups"},
		"cleanup without time": {"cleanup:\n  after: 1h\n  pending:\n    if: [no-groups]\n", "signup.time_attribute is not"},
		"cleanup without rule": {testkit.SignupTime + "cleanup:\n  after: 1h\n", "cleanup.pending.if is empty"},
		"bad match":            {testkit.SignupTime + "cleanup:\n  after: 1h\n  pending:\n    match: some\n    if: [no-groups]\n", "'all' or 'any'"},
		"bad condition":        {testkit.SignupTime + "cleanup:\n  after: 1h\n  pending:\n    if: [in-grup:x]\n", "unknown condition"},
		// A rule ignored because cleanup is off still has its syntax checked.
		"bad match, cleanup off":     {"cleanup:\n  pending:\n    match: some\n    if: [no-groups]\n", "'all' or 'any'"},
		"bad condition, cleanup off": {"cleanup:\n  after: 0\n  pending:\n    if: [in-grup:x]\n", "unknown condition"},
		"unknown key, cleanup off":   {"cleanup:\n  pending:\n    iff: [no-groups]\n", "iff"},
		"signup not pending": {
			testkit.SignupTime + "  groups: [household]\ncleanup:\n  after: 1h\n  pending:\n    if: [no-groups]\n",
			"would never delete anyone",
		},
		"time attribute in attributes": {testkit.SignupTime + "  attributes:\n    Signup-Time: x\n", "which is signup.time_attribute"},
		"bad proxy":                    {"trusted_proxies: [nope]\n", "trusted_proxies"},
		"underscore in time attribute": {"signup:\n  time_attribute: signup_time\n", "not a name LLDAP accepts"},
		// Of LLDAP's own dates, only the creation date suits an age.
		"another built-in date":   {"signup:\n  time_attribute: modified_date\n", "or creation_date"},
		"underscore in attribute": {"signup:\n  attributes:\n    is_approved: \"no\"\n", "not a name LLDAP accepts"},
	} {
		_, err := config.Parse([]byte(testkit.BaseConfig + tc.yaml))
		if err == nil || !strings.Contains(err.Error(), tc.err) {
			t.Errorf("%s: err = %v, want one containing '%s'", name, err, tc.err)
		}
	}
	if _, err := config.Parse([]byte("")); err == nil || !strings.Contains(err.Error(), "lldap.url") {
		t.Errorf("empty config: err = %v, want lldap.url required", err)
	}
}

// With cleanup off, a pending rule may stay in the config and is ignored:
// nothing it would need with cleanup on is required. Here it has no
// signup.time_attribute, and does not match a user as a signup creates them.
func TestPendingRuleIgnoredWithCleanupOff(t *testing.T) {
	rule := "  pending:\n    match: any\n    if: [in-group:pending, lacks:approved=yes]\n"
	for _, after := range []string{"", "  after: 0\n", "  after: -1\n"} {
		cfg := testkit.Config(t, "signup:\n  groups: [household]\n  attributes:\n    approved: \"yes\"\ncleanup:\n"+after+rule)
		if cfg.Cleanup.After.On() || len(cfg.Rule().Conditions) != 0 {
			t.Errorf("after '%s': cleanup on = %v, rule = %+v; want cleanup off and no rule in use", strings.TrimSpace(after), cfg.Cleanup.After.On(), cfg.Rule())
		}
	}
}

// Without signup.time_attribute, any attribute name is free for
// signup.attributes, including the one the examples use for the time.
func TestAttributesFreeWithoutTimeAttribute(t *testing.T) {
	testkit.Config(t, "signup:\n  attributes:\n    signup-time: x\n")
}

func TestSignupMatchesRule(t *testing.T) {
	for name, yaml := range map[string]string{
		"pending group":  testkit.SignupTime + "  groups: [pending]\ncleanup:\n  after: 1h\n  pending:\n    if: [in-group:pending]\n",
		"no groups":      testkit.SignupTime + "cleanup:\n  after: 1h\n  pending:\n    if: [no-groups]\n",
		"attribute":      testkit.SignupTime + "  groups: [household]\n  attributes:\n    approved: \"no\"\ncleanup:\n  after: 1h\n  pending:\n    if: [lacks:approved=yes]\n",
		"any":            testkit.SignupTime + "  groups: [pending]\ncleanup:\n  after: 1h\n  pending:\n    match: any\n    if: [in-group:pending, not-in-group:household]\n",
		"time attribute": testkit.SignupTime + "cleanup:\n  after: 1h\n  pending:\n    if: [has:signup-time]\n",
	} {
		if _, err := config.Parse([]byte(testkit.BaseConfig + yaml)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestTLSConfig(t *testing.T) {
	const pair = "  cert: tls/fullchain.pem\n  key: tls/privkey.pem\n"
	for name, tc := range map[string]struct{ yaml, err string }{
		"cert without key":   {"tls:\n  cert: tls/fullchain.pem\n", "tls.cert and tls.key go together"},
		"https without cert": {"tls:\n  serve: https\n", "tls.serve is 'https', which serves HTTPS, but tls.cert and tls.key are not set"},
		"bad serve":          {"tls:\n" + pair + "  serve: tls\n", "use both, https or http"},
		"listen with http":   {"tls:\n" + pair + "  serve: http\n  listen: 0.0.0.0:8443\n", "tls.serve http serves no HTTPS"},
		"listen twice":       {"listen: 0.0.0.0:8443\ntls:\n" + pair + "  listen: 0.0.0.0:8443\n", "the same as listen"},
		"bad tls.listen":     {"tls:\n" + pair + "  listen: 8443\n", "tls.listen '8443' is not an address and port"},
		"bad listen":         {"listen: 8080\n", "listen '8080' is not an address and port"},
	} {
		_, err := config.Parse([]byte(testkit.BaseConfig + tc.yaml))
		if err == nil || !strings.Contains(err.Error(), tc.err) {
			t.Errorf("%s: err = %v, want one containing '%s'", name, err, tc.err)
		}
	}

	for yaml, want := range map[string]string{
		"":                                  config.ServeHTTP,
		"tls:\n" + pair:                     config.ServeBoth,
		"tls:\n" + pair + "  serve: http\n": config.ServeHTTP,
	} {
		cfg := testkit.Config(t, yaml)
		if cfg.TLS.Serve != want {
			t.Errorf("%q: serve '%s', want '%s'", yaml, cfg.TLS.Serve, want)
		}
	}
}

// Load reads the certificate's paths relative to the config file's folder,
// so the service finds them from any working directory.
func TestTLSPathsRelativeToConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	text := testkit.BaseConfig + "tls:\n  cert: tls/fullchain.pem\n  key: /elsewhere/privkey.pem\n"
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.TLS.Cert != filepath.Join(dir, "tls/fullchain.pem") || cfg.TLS.Key != "/elsewhere/privkey.pem" {
		t.Errorf("cert '%s', key '%s'; want the relative one under '%s' and the absolute one as written", cfg.TLS.Cert, cfg.TLS.Key, dir)
	}
}
