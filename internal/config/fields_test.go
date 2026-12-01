package config_test

import (
	"strings"
	"testing"

	"github.com/MadReasonable/lldap-self-service/internal/config"
	"github.com/MadReasonable/lldap-self-service/internal/testkit"
)

// Left out, signup.form is the form the service has always had.
func TestDefaultFields(t *testing.T) {
	cfg := testkit.Config(t, "")
	var got []string
	for _, f := range cfg.Fields() {
		s := f.Name + ":" + f.Label + ":" + f.Hint
		if f.Required {
			s += ":required"
		}
		got = append(got, s)
	}
	want := []string{
		"user_id:Username:a-Z 0-9 .-_:required",
		"display_name:Display name:How your name is shown to others",
		"mail:Email address:Password link is sent here:required",
		"first_name:First name::required",
		"last_name:Last name:optional",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("default fields:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestConfiguredFields(t *testing.T) {
	cfg := testkit.Config(t, testkit.CustomForm)
	var got []string
	for _, f := range cfg.Fields() {
		s := f.Name + ":" + f.Label + ":" + f.Hint
		if f.Required {
			s += ":required"
		}
		got = append(got, s)
	}
	want := []string{
		"mail:Email:Password link is sent here:required",
		"user_id:Username::required",
		"nickname:Nickname:What friends call you",
		"shirt-size:shirt-size::required",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("fields:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestFieldErrors(t *testing.T) {
	both := "    - field: user_id\n    - field: mail\n"
	for name, tc := range map[string]struct{ yaml, err string }{
		"no user_id":        {"signup:\n  form:\n    - field: mail\n", "no 'user_id' field"},
		"no mail":           {"signup:\n  form:\n    - field: user_id\n", "no 'mail' field"},
		"optional user_id":  {"signup:\n  form:\n    - field: user_id\n      required: false\n    - field: mail\n", "cannot be optional"},
		"optional mail":     {"signup:\n  form:\n    - field: user_id\n    - field: mail\n      required: false\n", "cannot be optional"},
		"no field":          {"signup:\n  form:\n" + both + "    - label: x\n", "has no field"},
		"twice":             {"signup:\n  form:\n" + both + "    - field: mail\n", "already in the list"},
		"twice in capitals": {"signup:\n  form:\n" + both + "    - field: Nick\n    - field: nick\n", "already in the list"},
		// Names other tools use are refused with LLDAP's, not read as new
		// text attributes.
		"username":    {"signup:\n  form:\n    - field: username\n    - field: mail\n", "is 'user_id' in LLDAP"},
		"email":       {"signup:\n  form:\n    - field: user_id\n    - field: email\n", "is 'mail' in LLDAP"},
		"read-only":   {"signup:\n  form:\n" + both + "    - field: creation_date\n", "LLDAP sets itself"},
		"uuid":        {"signup:\n  form:\n" + both + "    - field: UUID\n", "LLDAP sets itself"},
		"bad name":    {"signup:\n  form:\n" + both + "    - field: shirt_size\n", "not a name LLDAP accepts"},
		"unknown key": {"signup:\n  form:\n" + both + "    - field: avatar\n      size: 5\n", "size"},
		"old key":     {"signup:\n  form:\n" + both + "    - attribute: nickname\n", "attribute"},
		"old list":    {"signup:\n  fields:\n" + both, "fields"},
		"also given":  {"signup:\n  attributes:\n    team: red\n  form:\n" + both + "    - field: Team\n", "signup.attributes also sets"},
		"is the time": {testkit.SignupTime + "  form:\n" + both + "    - field: signup-time\n", "which is signup.time_attribute"},
		"self-approval": {
			testkit.SignupTime + "  form:\n" + both + "    - field: approved\ncleanup:\n  after: 1h\n  pending:\n    if: [lacks:approved=yes]\n",
			"could approve themselves",
		},
	} {
		_, err := config.Parse([]byte(testkit.BaseConfig + tc.yaml))
		if err == nil || !strings.Contains(err.Error(), tc.err) {
			t.Errorf("%s: err = %v, want one containing '%s'", name, err, tc.err)
		}
	}
}
