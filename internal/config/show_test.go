package config_test

import (
	"bytes"
	"reflect"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/MadReasonable/lldap-self-service/internal/config"
	"github.com/MadReasonable/lldap-self-service/internal/testkit"
)

// showConfigs are configs of each kind show-config must print: each
// password method, both URL keys, a form of its own, cleanup on and off,
// and every hook.
var showConfigs = map[string]string{
	"smallest": testkit.BaseConfig,
	"only login_url": testkit.LLDAPConfig + "password:\n  method: authelia\n" +
		"login_url: https://auth.example.com/?rd=https%3A%2F%2Fapps.example.com\n" +
		"hooks:\n  cleanup:\n    post:\n      command: [/usr/local/bin/notify, --deleted]\n",
	"lldap, a link":      testkit.LLDAPConfig + "password:\n  method: lldap\n  on_failure: keep\nlogin_url: https://home.example.com\n",
	"command":            testkit.LLDAPConfig + "password:\n  method: command\n  command: [/usr/local/bin/send, --new]\n  timeout: 90s\n",
	"none":               testkit.LLDAPConfig + "password:\n  method: none\n",
	"form, default form": testkit.LLDAPConfig + "  ldap_url: ldaps://lldap.example.com:6360\npassword:\n  method: form\n",
	"form, a form of its own": testkit.LLDAPConfig + "  ldap_url: ldap://127.0.0.1:3890\npassword:\n  method: form\n" +
		"signup:\n  form:\n    - field: user_id\n    - field: password\n      hint: Make it long\n    - field: mail\n",
	"https apart": testkit.BaseConfig + "listen: 0.0.0.0:8080\ntls:\n  cert: /etc/lldap-self-service/tls/fullchain.pem\n" +
		"  key: /etc/lldap-self-service/tls/privkey.pem\n  serve: https\n  listen: 0.0.0.0:8443\n",
	// Every piece of page text as text, then as a file.
	"page text": testkit.LLDAPConfig + `  ldap_url: ldap://127.0.0.1:3890
password:
  method: form
login_url: https://home.example.com
page:
  assets:
    directory: /etc/lldap-self-service/assets
    url_path: /public
  sources:
    images: [self, data, 'https://cdn.example.com']
    fonts: []
    stylesheets: ['https://cdn.example.com']
  stylesheet:
    file: /etc/lldap-self-service/style.css
    mode: replace
  favicon:
    - file: /etc/lldap-self-service/favicon.ico
      sizes: [16x16, 32x32]
  signup:
    browser_title: Join
    title: Join us
    header: Example
    intro: Welcome.
    button: Join
    button_busy: Joining...
    repeat_password: Again
    signin: Sign in instead
    footer: Ask for help
  signup_confirmation:
    browser_title: Joined
    title: Welcome, {{.Username}}
    header: Example
    message: You are in.
    footer: Ask for help
`,
	"page files": testkit.LLDAPConfig + `  ldap_url: ldap://127.0.0.1:3890
password:
  method: form
login_url: https://home.example.com
page:
  assets:
    directory: /etc/lldap-self-service/assets
  stylesheet:
    file: /etc/lldap-self-service/style.css
  signup:
    title_file: /etc/lldap-self-service/title.html
    header_file: /etc/lldap-self-service/header.html
    intro_file: /etc/lldap-self-service/intro.html
    button_file: /etc/lldap-self-service/button.html
    button_busy_file: /etc/lldap-self-service/busy.html
    repeat_password_file: /etc/lldap-self-service/repeat.html
    signin_file: /etc/lldap-self-service/signin.html
    footer_file: /etc/lldap-self-service/footer.html
  signup_confirmation:
    title_file: /etc/lldap-self-service/done-title.html
    header_file: /etc/lldap-self-service/header.html
    message_file: /etc/lldap-self-service/done.html
    footer_file: /etc/lldap-self-service/footer.html
`,
	"everything": testkit.BaseConfig + `listen: 0.0.0.0:9000
trusted_proxies: [10.0.0.1, 192.0.2.0/24]
limits:
  window: 90m
signup:
  time_attribute: signup-time
  groups: [pending]
  attributes:
    approved: "no"
    team: red
  form:
    - field: user_id
      hint: ""
    - field: mail
      label: Email
    - field: nickname
      required: true
cleanup:
  after: 168h
  pending:
    match: any
    if: [in-group:pending, lacks:approved=yes]
hooks:
  signup:
    pre:
      command: [/usr/local/bin/check-blocklist]
    post:
      command: [/usr/local/bin/notify, --signup]
      timeout: 10s
      on_failure: undo
  cleanup:
    pre:
      command: [/usr/local/bin/notify, --deleting]
`,
}

func show(t *testing.T, cfg *config.Config) string {
	t.Helper()
	var out bytes.Buffer
	if err := cfg.Show(&out); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

// settings is a config's text as plain data, without comments, to compare
// what two configs set.
func settings(t *testing.T, text string) any {
	t.Helper()
	var v any
	if err := yaml.Unmarshal([]byte(text), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

// What show-config prints loads as a config, and that config shows the
// same settings: the output can stand in for the file.
func TestShowLoadsBackTheSame(t *testing.T) {
	for name, text := range showConfigs {
		cfg, err := config.Parse([]byte(text))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		shown := show(t, cfg)
		again, err := config.Parse([]byte(shown))
		if err != nil {
			t.Errorf("%s: the output does not load: %v\n%s", name, err, shown)
			continue
		}
		if a, b := settings(t, shown), settings(t, show(t, again)); !reflect.DeepEqual(a, b) {
			t.Errorf("%s: loading the output changed the settings:\n%s\nthen:\n%s", name, shown, show(t, again))
		}
	}
}

// Each value the file does not give says where it came from, and each
// setting the service ignores says so; values the file gives carry no
// comment.
func TestShowSaysWhereValuesCameFrom(t *testing.T) {
	for _, tc := range []struct {
		config     string
		want, lack []string
	}{
		{"smallest", []string{
			"listen: 127.0.0.1:8080 # default",
			"login_url: https://login.example.com # from authelia.url",
			"form: # default form",
			"after: 0 # cleanup is off",
			"images: [self] # default",
			"stylesheets: [self] # default",
		}, []string{"\n  url: https://login.example.com #", "hooks:", "assets:", "stylesheet:", "favicon:"}},
		{"page files", []string{"directory: /etc/lldap-self-service/assets\n", "url_path: /assets # default", "file: /etc/lldap-self-service/style.css\n", "mode: merge # default"}, nil},
		{"page text", []string{"url_path: /public\n", "mode: replace\n", "images: [self, data, 'https://cdn.example.com']\n", "fonts: []\n", "stylesheets: ['https://cdn.example.com']\n", "- file: /etc/lldap-self-service/favicon.ico\n", "sizes: [16x16, 32x32]\n"}, nil},
		{"only login_url", []string{
			"url: https://auth.example.com # from login_url, without its query",
			"cleanup: # ignored: cleanup is off",
		}, []string{"login_url: https://auth.example.com/?rd=https%3A%2F%2Fapps.example.com #"}},
		{"lldap, a link", []string{"on_failure: keep\n", "login_url: https://home.example.com\n"}, []string{"authelia:"}},
		{"command", []string{"command: [/usr/local/bin/send, --new]", "timeout: 1m30s\n", "on_failure: undo # default"}, nil},
		{"none", nil, []string{"on_failure", "login_url"}},
		{"everything", []string{
			"window: 1h30m\n",
			"per_address: 3 # default",
			"label: Email\n",
			"label: Username # default",
			"hint: \"\"\n",
			"match: any\n",
			"timeout: 30s # default",
			"on_failure: undo\n",
		}, []string{"default form", "ignored", "cleanup is off"}},
	} {
		cfg, err := config.Parse([]byte(showConfigs[tc.config]))
		if err != nil {
			t.Fatalf("%s: %v", tc.config, err)
		}
		shown := show(t, cfg)
		for _, want := range tc.want {
			if !strings.Contains(shown, want) {
				t.Errorf("%s: output lacks %q:\n%s", tc.config, want, shown)
			}
		}
		for _, lack := range tc.lack {
			if strings.Contains(shown, lack) {
				t.Errorf("%s: output has %q:\n%s", tc.config, lack, shown)
			}
		}
	}
}

// Every key the config file can hold is printed by show-config for at
// least one of showConfigs. A key added to Config without its line in the
// printer, or without a config here that sets it, fails this test, so
// show-config cannot silently leave a setting out.
func TestShowPrintsEveryKey(t *testing.T) {
	printed := map[string]bool{}
	for name, text := range showConfigs {
		cfg, err := config.Parse([]byte(text))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var doc yaml.Node
		if err := yaml.Unmarshal([]byte(show(t, cfg)), &doc); err != nil {
			t.Fatal(err)
		}
		printedKeys(doc.Content[0], "", printed)
	}
	// Keys the type has but the config refuses, so no config can set them:
	// every hook shares HookConfig, and only hooks.signup.post takes
	// on_failure.
	refused := map[string]bool{
		"hooks.signup.pre.on_failure":   true,
		"hooks.cleanup.pre.on_failure":  true,
		"hooks.cleanup.post.on_failure": true,
	}
	for _, key := range configKeys(reflect.TypeOf(config.Config{}), "") {
		if !printed[key] && !refused[key] {
			t.Errorf("show-config never printed '%s'; add it to the printer (show.go), and to a config in showConfigs that sets it", key)
		}
	}
}

// configKeys lists every key path the config file can hold, from the yaml
// tags of t's fields: "signup.form[].label" for a key in each list entry.
// A type that decodes itself, such as a duration, and a map, whose keys
// are free, end a path.
func configKeys(t reflect.Type, prefix string) []string {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() == reflect.Slice && t.Elem().Kind() == reflect.Struct {
		return configKeys(t.Elem(), prefix+"[]")
	}
	if t.Kind() != reflect.Struct || reflect.PointerTo(t).Implements(reflect.TypeOf((*yaml.Unmarshaler)(nil)).Elem()) {
		return []string{prefix}
	}
	var keys []string
	for i := range t.NumField() {
		f := t.Field(i)
		tag, opts, _ := strings.Cut(f.Tag.Get("yaml"), ",")
		if !f.IsExported() || tag == "-" {
			continue
		}
		if opts == "inline" {
			keys = append(keys, configKeys(f.Type, prefix)...)
			continue
		}
		path := tag
		if prefix != "" {
			path = prefix + "." + tag
		}
		keys = append(keys, configKeys(f.Type, path)...)
	}
	return keys
}

// printedKeys records every key path in n, as configKeys writes them.
func printedKeys(n *yaml.Node, prefix string, into map[string]bool) {
	switch n.Kind {
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			path := n.Content[i].Value
			if prefix != "" {
				path = prefix + "." + path
			}
			into[path] = true
			// A map's keys are names of the installer's own, not config
			// keys, so stop there, as configKeys does.
			if path != "signup.attributes" {
				printedKeys(n.Content[i+1], path, into)
			}
		}
	case yaml.SequenceNode:
		for _, item := range n.Content {
			if item.Kind == yaml.MappingNode {
				printedKeys(item, prefix+"[]", into)
			}
		}
	}
}
