package signup

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/MadReasonable/lldap-self-service/internal/authelia"
	"github.com/MadReasonable/lldap-self-service/internal/config"
	"github.com/MadReasonable/lldap-self-service/internal/directory"
	"github.com/MadReasonable/lldap-self-service/internal/password"
	"github.com/MadReasonable/lldap-self-service/internal/testkit"
)

func newTestSignup(t *testing.T, extra string) (*Signup, *testkit.Directory, *testkit.Step) {
	t.Helper()
	dir := testkit.NewDirectory()
	dir.GroupNames["pending"] = 7
	reset := &testkit.Step{}
	s := mustNew(t, testkit.Config(t, extra), dir, reset)
	s.now = func() time.Time { return time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC) }
	return s, dir, reset
}

// mustNew is New for a config whose page text is known to be good.
func mustNew(t *testing.T, cfg *config.Config, dir Directory, step password.Step) *Signup {
	t.Helper()
	s, err := New(cfg, dir, step, testkit.DiscardLog())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSignupCreates(t *testing.T) {
	// The signup time is recorded because signup.time_attribute is set;
	// cleanup is off.
	s, dir, reset := newTestSignup(t, testkit.SignupTime+"  groups: [pending]\n  attributes:\n    approved: \"no\"\n")
	f := testkit.Form(" Alice ", "alice@example.com")
	f = testkit.With(f, "display_name", " Alice A ")
	f = testkit.With(f, "first_name", "Alice")
	f = testkit.With(f, "last_name", "Anders")
	w := testkit.Post(s.Handler(), f, nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Check <strong>alice@example.com</strong>") {
		t.Fatalf("status %d, body:\n%s", w.Code, w.Body)
	}
	u, ok := dir.Accounts["alice"]
	if !ok {
		t.Fatal("user 'alice' not created; the username should be lower-cased")
	}
	if u.Email != "alice@example.com" || u.DisplayName != "Alice A" {
		t.Errorf("user = %+v", u)
	}
	for attr, want := range map[string]string{
		"first_name":  "Alice",
		"last_name":   "Anders",
		"signup-time": "2026-12-01T12:00:00Z",
		"approved":    "no",
	} {
		if got := u.Attributes[attr]; len(got) != 1 || got[0] != want {
			t.Errorf("%s = %v, want %s", attr, got, want)
		}
	}
	if len(u.Groups) != 1 || u.Groups[0] != "pending" {
		t.Errorf("groups = %v", u.Groups)
	}
	if len(reset.Sent) != 1 || reset.Sent[0] != "alice" {
		t.Errorf("reset sent to %v", reset.Sent)
	}
}

// Without signup.time_attribute, a signup sets only LLDAP's built-in
// attributes.
func TestSignupWithoutTimeAttribute(t *testing.T) {
	s, dir, _ := newTestSignup(t, "")
	if w := testkit.Post(s.Handler(), testkit.Form("carl", "carl@example.com"), nil); w.Code != http.StatusOK {
		t.Fatalf("status %d, body:\n%s", w.Code, w.Body)
	}
	for name := range dir.Accounts["carl"].Attributes {
		if name != "first_name" {
			t.Errorf("attribute '%s' was set; want only the built-in first_name", name)
		}
	}
}

func TestSignupWithoutOptionalNames(t *testing.T) {
	s, dir, _ := newTestSignup(t, "")
	f := testkit.With(testkit.Form("BertK", "bert@example.com"), "display_name", " ")
	w := testkit.Post(s.Handler(), f, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d, body:\n%s", w.Code, w.Body)
	}
	u, ok := dir.Accounts["bertk"]
	if !ok {
		t.Fatalf("user 'bertk' not created; the username should be lower-cased for LLDAP: %v", dir.Accounts)
	}
	if u.DisplayName != "BertK" {
		t.Errorf("display name '%s', want the username as typed, 'BertK'", u.DisplayName)
	}
	// The page shows the username as the person typed it, so they
	// recognize it; LLDAP takes it in any case at a sign-in.
	if !strings.Contains(w.Body.String(), "enter the username <strong>BertK</strong>") {
		t.Errorf("the page does not give the username as typed, 'BertK', to sign in with; body:\n%s", w.Body)
	}
	if _, ok := u.Attributes["last_name"]; ok {
		t.Error("an empty last name was set; it should be left unset")
	}
}

func TestSignupRefusals(t *testing.T) {
	s, dir, reset := newTestSignup(t, "")
	dir.Accounts["taken"] = directory.User{ID: "taken", Email: "taken@example.com"}
	h := s.Handler()

	for name, tc := range map[string]struct {
		form   url.Values
		status int
		text   string
	}{
		"bad username":      {testkit.Form("a", "a@example.com"), http.StatusBadRequest, "Use 2 to 32"},
		"bad email":         {testkit.Form("anna", "Anna <a@example.com>"), http.StatusBadRequest, "Enter an email address"},
		"email as username": {testkit.Form("anna@example.com", "a@example.com"), http.StatusBadRequest, "Use 2 to 32"},
		"no first name":     {testkit.With(testkit.Form("anna", "a@example.com"), "first_name", ""), http.StatusBadRequest, "Required."},
		"control char":      {testkit.With(testkit.Form("anna", "a@example.com"), "last_name", "A\x07"), http.StatusBadRequest, "Use up to"},
		"taken":             {testkit.Form("taken", "new@example.com"), http.StatusConflict, "username is taken"},
	} {
		w := testkit.Post(h, tc.form, nil)
		if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.text) {
			t.Errorf("%s: status %d, want %d with '%s'; body:\n%s", name, w.Code, tc.status, tc.text, w.Body)
		}
	}
	if len(dir.Accounts) != 1 || len(reset.Sent) != 0 {
		t.Errorf("refusals changed the directory: %v, resets %v", dir.Accounts, reset.Sent)
	}
}

func TestSignupEmailInUseShowsDialog(t *testing.T) {
	s, dir, reset := newTestSignup(t, "")
	dir.Accounts["taken"] = directory.User{ID: "taken", Email: "taken@example.com"}
	w := testkit.Post(s.Handler(), testkit.Form("newname", "TAKEN@example.com"), nil)
	body := w.Body.String()
	if w.Code != http.StatusConflict {
		t.Errorf("status %d, want %d", w.Code, http.StatusConflict)
	}
	for _, want := range []string{
		"<dialog open",
		"<strong>TAKEN@example.com</strong> already has an account",
		`<a href="https://login.example.com">Go to the sign-in page</a>`,
		`<form method="dialog"`,
		`value="newname"`, // the form behind the dialog keeps what was typed
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks '%s'; body:\n%s", want, body)
		}
	}
	if len(dir.Accounts) != 1 || len(reset.Sent) != 0 {
		t.Errorf("an account was created or a reset sent: %v, %v", dir.Accounts, reset.Sent)
	}
}

func TestSignupUndoesFailures(t *testing.T) {
	for name, tc := range map[string]struct {
		addErr, resetErr error
		status           int
	}{
		"group fails":      {addErr: errors.New("boom"), status: http.StatusInternalServerError},
		"reset fails":      {resetErr: errors.New("boom"), status: http.StatusInternalServerError},
		"reset rate limit": {resetErr: authelia.ErrResetLimited, status: http.StatusServiceUnavailable},
	} {
		s, dir, reset := newTestSignup(t, "signup:\n  groups: [pending]\n")
		dir.FailAdd = tc.addErr
		reset.Err = tc.resetErr
		w := testkit.Post(s.Handler(), testkit.Form("alice", "alice@example.com"), nil)
		if w.Code != tc.status {
			t.Errorf("%s: status %d, want %d", name, w.Code, tc.status)
		}
		if _, ok := dir.Accounts["alice"]; ok {
			t.Errorf("%s: user left behind", name)
		}
		if len(dir.Deleted) != 1 {
			t.Errorf("%s: deleted %v, want alice once", name, dir.Deleted)
		}
	}
}

func TestSignupGroupNameIgnoresCase(t *testing.T) {
	s, dir, _ := newTestSignup(t, "signup:\n  groups: [PENDING]\n")
	if w := testkit.Post(s.Handler(), testkit.Form("alice", "alice@example.com"), nil); w.Code != http.StatusOK {
		t.Fatalf("status %d, body:\n%s", w.Code, w.Body)
	}
	if g := dir.Accounts["alice"].Groups; len(g) != 1 || g[0] != "pending" {
		t.Errorf("groups %v, want the existing group 'pending'", g)
	}
}

func TestSignupMissingGroupCreatesNothing(t *testing.T) {
	s, dir, _ := newTestSignup(t, "signup:\n  groups: [nonexistent]\n")
	w := testkit.Post(s.Handler(), testkit.Form("alice", "alice@example.com"), nil)
	if w.Code != http.StatusInternalServerError || len(dir.Accounts) != 0 || len(dir.Deleted) != 0 {
		t.Errorf("status %d, users %v, deleted %v", w.Code, dir.Accounts, dir.Deleted)
	}
}

func TestSignupRateLimit(t *testing.T) {
	s, _, _ := newTestSignup(t, "limits:\n  per_address: 2\n")
	h := s.Handler()
	for i, want := range []int{http.StatusOK, http.StatusOK, http.StatusTooManyRequests} {
		name := []string{"anna", "bert", "carl"}[i]
		w := testkit.Post(h, testkit.Form(name, name+"@example.com"), nil)
		if w.Code != want {
			t.Errorf("attempt %d: status %d, want %d", i+1, w.Code, want)
		}
	}
}

func TestSignupRefusesCrossOrigin(t *testing.T) {
	s, dir, _ := newTestSignup(t, "")
	w := testkit.Post(s.Handler(), testkit.Form("alice", "alice@example.com"), map[string]string{"Sec-Fetch-Site": "cross-site"})
	if w.Code != http.StatusForbidden || len(dir.Accounts) != 0 {
		t.Errorf("status %d, users %v", w.Code, dir.Accounts)
	}
}

// A browser runs an inline script only if its exact text hashes to a value
// in the page's Content-Security-Policy, so a change to the script or to how
// the template writes it would silently turn the placeholder off.
func TestScriptMatchesPolicy(t *testing.T) {
	s, _, _ := newTestSignup(t, "")
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
	body := w.Body.String()
	start := strings.Index(body, "<script>")
	end := strings.Index(body, "</script>")
	if start < 0 || end < start {
		t.Fatalf("no script in the page:\n%s", body)
	}
	sum := sha256.Sum256([]byte(body[start+len("<script>") : end]))
	want := "script-src 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
	if csp := w.Header().Get("Content-Security-Policy"); !strings.Contains(csp, want) {
		t.Errorf("policy '%s' lacks %s", csp, want)
	}
}

// The policy names the sources the config lists, kind by kind, and keeps
// what the page itself needs whatever the lists hold: its inline styles,
// its one script, and posts to itself.
func TestPolicyListsTheConfigsSources(t *testing.T) {
	for _, tc := range []struct {
		config string
		want   []string
	}{
		{"", []string{"default-src 'none'", "img-src 'self'", "font-src 'self'", "style-src 'unsafe-inline' 'self'", "form-action 'self'"}},
		{"page:\n  sources:\n    images: [self, data, 'https://cdn.example.com']\n    fonts: ['https://fonts.example.com:8443']\n    stylesheets: []\n",
			[]string{"img-src 'self' data: https://cdn.example.com", "font-src https://fonts.example.com:8443", "style-src 'unsafe-inline'", "script-src 'sha256-"}},
		{"page:\n  sources:\n    images: []\n    fonts: []\n", []string{"img-src 'none'", "font-src 'none'", "style-src 'unsafe-inline' 'self'"}},
	} {
		s, _, _ := newTestSignup(t, tc.config)
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
		directives := strings.Split(w.Header().Get("Content-Security-Policy"), "; ")
		for _, want := range tc.want {
			found := false
			for _, d := range directives {
				if d == want || (strings.HasSuffix(want, "-") && strings.HasPrefix(d, want)) {
					found = true
				}
			}
			if !found {
				t.Errorf("config %q: policy %q lacks the directive %q", tc.config, directives, want)
			}
		}
	}
}

func TestDisplayNamePlaceholderAfterError(t *testing.T) {
	s, _, _ := newTestSignup(t, "")
	f := testkit.With(testkit.With(testkit.Form("Carla", "carla@example.com"), "display_name", ""), "first_name", "")
	body := testkit.Post(s.Handler(), f, nil).Body.String()
	if !strings.Contains(body, `name="display_name" value="" placeholder="Carla"`) {
		t.Errorf("the display name field does not show the username; body:\n%s", body)
	}
}

func TestFormPage(t *testing.T) {
	s, _, _ := newTestSignup(t, "page:\n  signup:\n    title: Join us\n")
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
	body := w.Body.String()
	if w.Code != http.StatusOK || !strings.Contains(body, "<h1>Join us</h1>") || strings.Contains(body, "<dialog") {
		t.Errorf("status %d, body:\n%s", w.Code, body)
	}
	// Browsers fill a field marked autocomplete="username" with a saved
	// email address, which is never a valid username here.
	if !strings.Contains(body, `name="user_id" value="" autocomplete="off"`) {
		t.Errorf("the username field does not turn off autofill; body:\n%s", body)
	}
	w = httptest.NewRecorder()
	s.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/other", nil))
	if w.Code != http.StatusNotFound {
		t.Errorf("/other: status %d", w.Code)
	}
}
