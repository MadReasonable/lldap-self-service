package signup

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/MadReasonable/lldap-self-service/internal/config"
	"github.com/MadReasonable/lldap-self-service/internal/testkit"
)

// Tests of the password field, for password.method form.

const formMethod = "  ldap_url: ldap://127.0.0.1:3890\npassword:\n  method: form\n"

// formSignup is a signup with password.method form and the default form,
// which ends with the password field.
func formSignup(t *testing.T) (*Signup, *testkit.Directory, *testkit.Step) {
	t.Helper()
	cfg, err := config.Parse([]byte(testkit.LLDAPConfig + formMethod))
	if err != nil {
		t.Fatal(err)
	}
	dir, step := testkit.NewDirectory(), &testkit.Step{}
	return New(cfg, dir, step, testkit.DiscardLog()), dir, step
}

func withPassword(password, repeat string) map[string]string {
	return map[string]string{
		"user_id": "alice", "mail": "alice@example.com", "first_name": "Alice",
		"password": password, "password_repeat": repeat,
	}
}

// The password field is two password boxes, the second asking for it
// again, and the email address has no hint about a password link.
func TestPasswordFieldPage(t *testing.T) {
	s, _, _ := formSignup(t)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
	body := w.Body.String()
	for _, want := range []string{
		`<label for="password">Password <span class="hint">(At least 8 characters)</span></label>`,
		`<input id="password" name="password" type="password" minlength="8" autocomplete="new-password" required>`,
		`<label for="password_repeat">Repeat password</label>`,
		`<input id="password_repeat" name="password_repeat" type="password" minlength="8" autocomplete="new-password" required>`,
		`<label for="mail">Email address</label>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %s; body:\n%s", want, body)
		}
	}
}

// A signup gives the password step the password as typed, spaces at either
// end included, and the done page says to sign in with it.
func TestSignupWithPassword(t *testing.T) {
	s, dir, step := formSignup(t)
	w := testkit.Post(s.Handler(), testkit.Values(withPassword(" correct horse ", " correct horse ")), nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Sign in with it and the password you chose.") {
		t.Fatalf("status %d, body:\n%s", w.Code, w.Body)
	}
	if _, ok := dir.Accounts["alice"]; !ok {
		t.Error("no user created")
	}
	if len(step.Passwords) != 1 || step.Passwords[0] != " correct horse " {
		t.Errorf("password step given %q, want the password as typed", step.Passwords)
	}
}

// A short password, or a repeat that differs, is refused before anything
// is created, and the page shown again does not contain the password.
func TestSignupRefusesPassword(t *testing.T) {
	for _, tc := range []struct{ password, repeat, want string }{
		{"seven77", "seven77", "Use at least 8 characters."},
		{"long enough", "long enougH", "The passwords don&#39;t match."},
	} {
		s, dir, step := formSignup(t)
		w := testkit.Post(s.Handler(), testkit.Values(withPassword(tc.password, tc.repeat)), nil)
		body := w.Body.String()
		if w.Code != http.StatusBadRequest || !strings.Contains(body, tc.want) {
			t.Errorf("'%s'/'%s': status %d, want 400 and '%s' in:\n%s", tc.password, tc.repeat, w.Code, tc.want, body)
		}
		if strings.Contains(body, tc.password) {
			t.Errorf("'%s': the page shown again contains the password", tc.password)
		}
		if len(dir.Accounts) != 0 || len(step.Sent) != 0 {
			t.Errorf("'%s': users %v, password step %v; want nothing done", tc.password, dir.Accounts, step.Sent)
		}
	}
}

// No hook is given the password: a program's input is the user as JSON,
// without it.
func TestHooksAreNotGivenThePassword(t *testing.T) {
	post, saved := testkit.RecordingScript(t, 0)
	s, _, _ := formSignup(t)
	s.cfg.Hooks.Signup.Post = testkit.Hook(post, config.OnFailureKeep)
	if w := testkit.Post(s.Handler(), testkit.Values(withPassword("correct horse", "correct horse")), nil); w.Code != http.StatusOK {
		t.Fatalf("status %d, body:\n%s", w.Code, w.Body)
	}
	raw, err := os.ReadFile(saved)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "correct horse") {
		t.Errorf("the post hook was given the password: %s", raw)
	}
}
