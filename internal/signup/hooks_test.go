package signup

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/MadReasonable/lldap-self-service/internal/command"
	"github.com/MadReasonable/lldap-self-service/internal/config"
	"github.com/MadReasonable/lldap-self-service/internal/directory"
	"github.com/MadReasonable/lldap-self-service/internal/testkit"
)

// Tests of what the password step's methods and the signup hooks do to a
// signup.

// hookSignup is a signup whose config is testkit.BaseConfig with the hooks
// given, each as a command or nil.
func hookSignup(t *testing.T, pre, post *command.Command, postOnFailure string) (*Signup, *testkit.Directory, *testkit.Step) {
	t.Helper()
	s, dir, step := newTestSignup(t, "")
	if pre != nil {
		s.cfg.Hooks.Signup.Pre = testkit.Hook(*pre, "")
	}
	if post != nil {
		s.cfg.Hooks.Signup.Post = testkit.Hook(*post, postOnFailure)
	}
	return s, dir, step
}

func TestSignupPreHook(t *testing.T) {
	pre, saved := testkit.RecordingScript(t, 0)
	s, dir, step := hookSignup(t, &pre, nil, "")
	if w := testkit.Post(s.Handler(), testkit.Form("Alice", "alice@example.com"), map[string]string{"X-Forwarded-For": "198.51.100.7"}); w.Code != http.StatusOK {
		t.Fatalf("status %d, body:\n%s", w.Code, w.Body)
	}
	in, ran := testkit.ReadInput(t, saved)
	if !ran || in.Event != "signup.pre" || in.User.ID != "alice" || in.User.DisplayName != "Test User" || in.Address == "" {
		t.Errorf("pre hook input %+v (ran %v), want the signup as it will be created, with its address", in, ran)
	}
	if got := in.User.Attributes["first_name"]; len(got) != 1 || got[0] != "Test" {
		t.Errorf("pre hook attributes %v, want first_name", in.User.Attributes)
	}
	if _, ok := dir.Accounts["alice"]; !ok || len(step.Sent) != 1 {
		t.Errorf("user created %v, password step run for %v; want both", ok, step.Sent)
	}
}

// A pre hook that fails refuses the signup before anything is created, and
// its message, if it printed one, is what the person sees.
func TestSignupPreHookRefuses(t *testing.T) {
	for name, tc := range map[string]struct{ body, want string }{
		"with a message":    {"echo 'Signups from this address are closed.'\nexit 1", "Signups from this address are closed."},
		"without a message": {"exit 1", "Your account could not be created."},
	} {
		pre := testkit.Script(t, tc.body)
		s, dir, step := hookSignup(t, &pre, nil, "")
		w := testkit.Post(s.Handler(), testkit.Form("alice", "alice@example.com"), nil)
		if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), tc.want) {
			t.Errorf("%s: status %d, want 403 and '%s' in:\n%s", name, w.Code, tc.want, w.Body)
		}
		if len(dir.Accounts) != 0 || len(dir.Deleted) != 0 || len(step.Sent) != 0 {
			t.Errorf("%s: users %v, deleted %v, password step %v; want nothing done", name, dir.Accounts, dir.Deleted, step.Sent)
		}
	}
}

func TestSignupPostHook(t *testing.T) {
	postHook, saved := testkit.RecordingScript(t, 0)
	s, _, _ := hookSignup(t, nil, &postHook, config.OnFailureKeep)
	if w := testkit.Post(s.Handler(), testkit.Form("alice", "alice@example.com"), nil); w.Code != http.StatusOK {
		t.Fatalf("status %d", w.Code)
	}
	in, ran := testkit.ReadInput(t, saved)
	if !ran || in.Event != "signup.post" || in.User.ID != "alice" {
		t.Errorf("post hook input %+v (ran %v)", in, ran)
	}

	// The post hook runs only after a password step that succeeded.
	postHook, saved = testkit.RecordingScript(t, 0)
	s, dir, step := hookSignup(t, nil, &postHook, config.OnFailureKeep)
	step.Err = errors.New("no mail")
	testkit.Post(s.Handler(), testkit.Form("bob", "bob@example.com"), nil)
	if _, ran := testkit.ReadInput(t, saved); ran || len(dir.Accounts) != 0 {
		t.Errorf("post hook ran %v, users %v; want neither after a failed password step", ran, dir.Accounts)
	}
}

func TestSignupPostHookFailure(t *testing.T) {
	for _, tc := range []struct {
		onFailure string
		status    int
		kept      bool
	}{
		{config.OnFailureKeep, http.StatusOK, true},
		{config.OnFailureUndo, http.StatusInternalServerError, false},
	} {
		postHook := testkit.Script(t, "echo 'not shown'\nexit 1")
		s, dir, _ := hookSignup(t, nil, &postHook, tc.onFailure)
		w := testkit.Post(s.Handler(), testkit.Form("alice", "alice@example.com"), nil)
		_, kept := dir.Accounts["alice"]
		if w.Code != tc.status || kept != tc.kept || strings.Contains(w.Body.String(), "not shown") {
			t.Errorf("on_failure %s: status %d, user kept %v; want %d and %v, and no message from the post hook", tc.onFailure, w.Code, kept, tc.status, tc.kept)
		}
	}
}

func TestPasswordStepOnFailure(t *testing.T) {
	// keep leaves the user, and tells the person setting up the password
	// failed, or the step's own message if it printed one.
	for message, want := range map[string]string{
		"":                     "setting up its password failed",
		"Call the front desk.": "Call the front desk.",
	} {
		s, dir, step := newTestSignup(t, "")
		s.cfg.Password.OnFailure = config.OnFailureKeep
		step.Err, step.Message = errors.New("no mail"), message
		w := testkit.Post(s.Handler(), testkit.Form("alice", "alice@example.com"), nil)
		if _, ok := dir.Accounts["alice"]; !ok || w.Code != http.StatusOK || !strings.Contains(w.Body.String(), want) {
			t.Errorf("keep, message '%s': status %d, user kept %v; want 200, the user, and '%s' in:\n%s", message, w.Code, ok, want, w.Body)
		}
	}

	// undo deletes the user, and shows the step's message if it printed one.
	s, dir, step := newTestSignup(t, "")
	step.Err, step.Message = errors.New("no mail"), "Mail is down; try tomorrow."
	w := testkit.Post(s.Handler(), testkit.Form("alice", "alice@example.com"), nil)
	if _, ok := dir.Accounts["alice"]; ok || w.Code != http.StatusInternalServerError || !strings.Contains(w.Body.String(), "Mail is down; try tomorrow.") {
		t.Errorf("undo: status %d, user kept %v; want 500, no user, and the step's message in:\n%s", w.Code, ok, w.Body)
	}
}

// The done page says what happens next for each method; a command's
// message replaces it.
func TestDonePageByMethod(t *testing.T) {
	for _, tc := range []struct {
		password, message, want, notWant string
	}{
		{"password:\n  method: lldap\n", "", "Check <strong>alice@example.com</strong>", "the sign-in page"},
		{"password:\n  method: lldap\nlogin_url: https://login.example.com\n", "", "the sign-in page", ""},
		{"password:\n  method: none\n", "", "It has no password yet", "Sign in"},
		{"password:\n  method: command\n  command: [/x]\n", "", "Your account <strong>alice</strong> was created.", "Check"},
		{"password:\n  method: command\n  command: [/x]\n", "Your password is on its way by post.", "Your password is on its way by post.", "Check"},
	} {
		cfg, err := config.Parse([]byte(testkit.LLDAPConfig + tc.password))
		if err != nil {
			t.Fatal(err)
		}
		s := New(cfg, testkit.NewDirectory(), &testkit.Step{Message: tc.message}, testkit.DiscardLog())
		w := testkit.Post(s.Handler(), testkit.Form("alice", "alice@example.com"), nil)
		body := w.Body.String()
		if w.Code != http.StatusOK || !strings.Contains(body, tc.want) || (tc.notWant != "" && strings.Contains(body, tc.notWant)) {
			t.Errorf("%s: status %d; want '%s' and not '%s' in:\n%s", strings.TrimSpace(tc.password), w.Code, tc.want, tc.notWant, body)
		}
	}
}

// Without a sign-in address, the form and the dialog show no link.
func TestNoSignInLink(t *testing.T) {
	cfg, err := config.Parse([]byte(testkit.LLDAPConfig + "password:\n  method: none\n"))
	if err != nil {
		t.Fatal(err)
	}
	dir := testkit.NewDirectory()
	dir.Accounts["bob"] = directory.User{ID: "bob", Email: "alice@example.com"}
	s := New(cfg, dir, &testkit.Step{}, testkit.DiscardLog())
	w := testkit.Post(s.Handler(), testkit.Form("alice", "alice@example.com"), nil)
	if body := w.Body.String(); !strings.Contains(body, "<dialog open") || strings.Contains(body, "href=") {
		t.Errorf("want the dialog without links:\n%s", body)
	}
}
