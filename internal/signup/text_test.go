package signup

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MadReasonable/lldap-self-service/internal/config"
	"github.com/MadReasonable/lldap-self-service/internal/testkit"
)

// textFile writes a file of page text and returns its path.
func textFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "text.html")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func getForm(s *Signup) string {
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
	return w.Body.String()
}

func wantAll(t *testing.T, body string, want []string, lack []string) {
	t.Helper()
	for _, s := range want {
		if !strings.Contains(body, s) {
			t.Errorf("the page lacks %q; body:\n%s", s, body)
		}
	}
	for _, s := range lack {
		if strings.Contains(body, s) {
			t.Errorf("the page has %q; body:\n%s", s, body)
		}
	}
}

// Plain text is escaped and files are not, each piece lands in its place,
// and a piece left out shows the built-in text or nothing.
func TestSignupPageText(t *testing.T) {
	header := textFile(t, `<img src="assets/logo.png" alt=""> Example`)
	signIn := textFile(t, `<p>Been here before? <a href="{{.LoginURL}}">Sign in</a></p>`)
	cfg, err := config.Parse([]byte(testkit.LLDAPConfig + formMethod + "login_url: https://home.example.com\n" +
		"page:\n  signup:\n    browser_title: Join\n    title: Join <us>\n    header_file: " + header +
		"\n    intro: Welcome & hello.\n    button: Join\n    button_busy: Joining...\n    repeat_password: Again\n    signin_file: " + signIn + "\n"))
	if err != nil {
		t.Fatal(err)
	}
	wantAll(t, getForm(mustNew(t, cfg, testkit.NewDirectory(), &testkit.Step{})), []string{
		"<title>Join</title>",
		`<header><img src="assets/logo.png" alt=""> Example</header>`,
		"<h1>Join &lt;us&gt;</h1>",
		`<div class="intro"><p>Welcome &amp; hello.</p></div>`,
		`<span class="label">Join</span><span class="busy-label">Joining...</span>`,
		`<label for="password_repeat">Again</label>`,
		`<div class="signin"><p>Been here before? <a href="https://home.example.com">Sign in</a></p></div>`,
	}, []string{"Already have an account?", "<footer>"})

	s, _, _ := newTestSignup(t, "")
	wantAll(t, getForm(s), []string{
		"<title>Sign up</title>",
		"<h1>Sign up</h1>",
		`<span class="label">Sign up</span><span class="busy-label">Creating your account...</span>`,
		`<div class="signin"><p>Already have an account? <a href="https://login.example.com">Sign in</a>.</p></div>`,
	}, []string{"<header>", `class="intro"`, "<footer>"})
}

// The confirmation page has its own pieces, with the new user's values in
// their placeholders, escaped wherever they land. The username is as
// typed, capitals included.
func TestConfirmationPageText(t *testing.T) {
	message := textFile(t, `<p>Hello <b>{{.DisplayName}}</b>, a link went to {{.Email}}.</p>`)
	s, _, _ := newTestSignup(t, "page:\n  signup:\n    header: Form header\n  signup_confirmation:\n    title: Welcome, {{.Username}}\n"+
		"    header: Done header\n    footer: Done footer\n    message_file: "+message+"\n")
	f := testkit.With(testkit.Form("Alice", "alice@example.com"), "display_name", "A <b>")
	w := testkit.Post(s.Handler(), f, nil)
	wantAll(t, w.Body.String(), []string{
		"<title>Welcome, Alice</title>",
		"<h1>Welcome, Alice</h1>",
		`<header><p>Done header</p></header>`,
		`<div class="confirmation">`,
		`<p>Hello <b>A &lt;b&gt;</b>, a link went to alice@example.com.</p>`,
		`<footer><p>Done footer</p></footer>`,
	}, []string{"Form header", "Check <strong>"})

	s, _, _ = newTestSignup(t, "")
	w = testkit.Post(s.Handler(), testkit.Form("alice", "alice@example.com"), nil)
	wantAll(t, w.Body.String(), []string{"<title>Account created</title>", "<h1>Account created</h1>", "Check <strong>alice@example.com</strong>"}, nil)
}

// The config's message is shown in place of the line the password program
// wrote for the person, which appears only where the message puts
// {{.CommandMessage}}. An account kept without a password is the
// exception: its page is about the failure, so the config's message is
// not shown.
func TestConfirmationMessageAndTheCommandsLine(t *testing.T) {
	const plain = "page:\n  signup_confirmation:\n    message: You are in.\n"
	const placed = "page:\n  signup_confirmation:\n    message: 'You are in. {{.CommandMessage}}'\n"
	const lldap = "password:\n  method: lldap\n"
	const keep = lldap + "  on_failure: keep\n"
	line := &testkit.Step{Message: "Ask <at> the desk."}
	for _, tc := range []struct {
		name   string
		config string
		step   *testkit.Step
		want   string
		lack   string
	}{
		{"message, no line", lldap + plain, &testkit.Step{}, "<p>You are in.</p>", ""},
		{"message without the placeholder", lldap + plain, line, "<p>You are in.</p>", "the desk"},
		{"message with the placeholder", lldap + placed, line, "<p>You are in. Ask &lt;at&gt; the desk.</p>", ""},
		{"placeholder, no line", lldap + placed, &testkit.Step{}, "<p>You are in. </p>", ""},
		{"no message", lldap, line, "<p>Ask &lt;at&gt; the desk.</p>", ""},
		{"kept", keep + plain, &testkit.Step{Err: errors.New("no mail")}, "setting up its password failed", "You are in."},
		{"kept, with a line", keep + plain, &testkit.Step{Err: errors.New("no mail"), Message: "Ask <at> the desk."}, "<p>Ask &lt;at&gt; the desk.</p>", "You are in."},
	} {
		cfg, err := config.Parse([]byte(testkit.LLDAPConfig + tc.config))
		if err != nil {
			t.Fatal(err)
		}
		w := testkit.Post(mustNew(t, cfg, testkit.NewDirectory(), tc.step).Handler(), testkit.Form("alice", "alice@example.com"), nil)
		body := w.Body.String()
		if !strings.Contains(body, tc.want) || (tc.lack != "" && strings.Contains(body, tc.lack)) {
			t.Errorf("%s: want %q and not %q; body:\n%s", tc.name, tc.want, tc.lack, body)
		}
	}
}

// The line the password program wrote is for the confirmation page; a
// placeholder for it on the signup page is always empty, even when the
// form is shown again with a message from a refused signup.
func TestCommandMessageIsEmptyOnTheSignupPage(t *testing.T) {
	s, _, _ := newTestSignup(t, "page:\n  signup:\n    intro: 'Line: [{{.CommandMessage}}]'\n")
	if body := getForm(s); !strings.Contains(body, "<p>Line: []</p>") {
		t.Errorf("want an empty placeholder; body:\n%s", body)
	}
}

// A piece that cannot be shown stops the service from starting, with the
// key it is under, and every such piece is reported at once.
func TestTextThatCannotBeShown(t *testing.T) {
	broken := textFile(t, "<p>{{.Emial}}</p>")
	for _, tc := range []struct {
		page string
		want []string
	}{
		{"    title: Hi {{.Name}}\n", []string{"page.signup.title:", "{{.DisplayName}}"}},
		{"    intro: \"{{.Username\"\n", []string{"page.signup.intro:"}},
		{"    header_file: /nonexistent/header.html\n", []string{"page.signup.header_file:", "no such file"}},
		{"    header_file: " + broken + "\n    footer: \"{{.Nope}}\"\n", []string{"page.signup.header_file:", broken, "Emial", "page.signup.footer:"}},
		{"    browser_title: \"{{.Nope}}\"\n", []string{"page.signup.browser_title:"}},
	} {
		_, err := New(testkit.Config(t, "page:\n  signup:\n"+tc.page), testkit.NewDirectory(), &testkit.Step{}, testkit.DiscardLog())
		if err == nil {
			t.Errorf("%q: no error", tc.page)
			continue
		}
		for _, want := range tc.want {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%q: error lacks %q: %v", tc.page, want, err)
			}
		}
	}
}
