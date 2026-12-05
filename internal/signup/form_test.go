package signup

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MadReasonable/lldap-self-service/internal/config"
	"github.com/MadReasonable/lldap-self-service/internal/directory"
	"github.com/MadReasonable/lldap-self-service/internal/testkit"
)

// The page shows the fields in the order listed, with their labels and
// hints, and only the ones listed. A hint's parentheses come from the
// page's default styles, not its markup.
func TestFormShowsConfiguredFields(t *testing.T) {
	s, _, _ := newTestSignup(t, testkit.CustomForm)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
	body := w.Body.String()
	last := -1
	for _, want := range []string{
		`<label for="mail">Email <span class="hint">Password link is sent here</span></label>`,
		`<input id="mail" name="mail" type="email"`,
		`<label for="user_id">Username</label>`,
		`<label for="nickname">Nickname <span class="hint">What friends call you</span></label>`,
		`<input id="shirt-size" name="shirt-size" value="" autocomplete="off" required>`,
	} {
		i := strings.Index(body, want)
		if i < 0 {
			t.Fatalf("page lacks %s; body:\n%s", want, body)
		}
		if i < last {
			t.Errorf("%s is out of order", want)
		}
		last = i
	}
	for _, absent := range []string{`name="first_name"`, `name="display_name"`, `enctype=`} {
		if strings.Contains(body, absent) {
			t.Errorf("page has %s, which this form does not list", absent)
		}
	}
}

func TestSignupWithCustomFields(t *testing.T) {
	s, dir, _ := newTestSignup(t, testkit.CustomForm)
	h := s.Handler()
	f := testkit.Values(map[string]string{"user_id": "Dana", "mail": "dana@example.com", "nickname": "", "shirt-size": ""})
	if w := testkit.Post(h, f, nil); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "Required.") {
		t.Errorf("missing required custom field: status %d", w.Code)
	}
	f.Set("shirt-size", "M")
	if w := testkit.Post(h, f, nil); w.Code != http.StatusOK {
		t.Fatalf("status %d, body:\n%s", w.Code, w.Body)
	}
	u := dir.Accounts["dana"]
	// No display name field: the username as typed. No first name field: unset.
	if u.DisplayName != "Dana" {
		t.Errorf("display name '%s', want 'Dana'", u.DisplayName)
	}
	if got := u.Attributes.Get("shirt-size"); len(got) != 1 || got[0] != "M" {
		t.Errorf("shirt-size = %v", got)
	}
	for _, unset := range []string{"nickname", "first_name", "last_name"} {
		if got := u.Attributes.Get(unset); got != nil {
			t.Errorf("%s = %v, want it unset", unset, got)
		}
	}
}

// The form's button is the styled primary button, with the spinner and the
// busy label the page's script shows while a signup is sent, and the script
// finds the form and the button by the ids the page gives them.
func TestSignUpButton(t *testing.T) {
	s, _, _ := newTestSignup(t, "")
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
	body := w.Body.String()
	for _, want := range []string{
		`<form id="signup" method="post"`,
		`<div class="fields">`,
		`<button type="submit" id="signup-button" class="primary"><span class="spinner" aria-hidden="true"></span><span class="label">Sign up</span><span class="busy-label">Creating your account...</span></button>`,
		`getElementById('signup')`,
		`getElementById('signup-button')`,
		`addEventListener('submit'`,
		`addEventListener('pageshow'`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %s", want)
		}
	}
}

// The parts of the page a stylesheet selects by are an interface: the
// page's name on <body>, <main> around the content, a wrapper per field
// with the field's name and whether it is wrong, and a class on each block.
func TestPageStructure(t *testing.T) {
	s, dir, _ := newTestSignup(t, "")
	form := getForm(s)
	wantAll(t, form, []string{
		`<body data-page="signup">`,
		"<main>\n<h1>Sign up</h1>",
		`<div class="field" data-field="user_id">`,
		`<div class="field" data-field="mail">`,
		`<div class="signin"><p>`,
		"</main>",
	}, []string{"invalid", `class="alert"`, "<dialog", `class="confirmation"`})

	wrong := testkit.Post(s.Handler(), testkit.With(testkit.Form("alice", "alice@example.com"), "first_name", ""), nil).Body.String()
	wantAll(t, wrong, []string{
		`<div class="field invalid" data-field="first_name">`,
		`<div class="field" data-field="user_id">`,
		`<p class="error">Required.</p>`,
	}, nil)

	dir.Accounts["taken"] = directory.User{ID: "taken", Email: "taken@example.com"}
	inUse := testkit.Post(s.Handler(), testkit.Form("newname", "taken@example.com"), nil).Body.String()
	wantAll(t, inUse, []string{`<dialog open id="email-in-use"`, `<form method="dialog" class="actions">`}, nil)

	done := testkit.Post(s.Handler(), testkit.Form("alice", "alice@example.com"), nil).Body.String()
	wantAll(t, done, []string{
		`<body data-page="signup_confirmation">`,
		"<main>\n<h1>Account created</h1>",
		`<div class="confirmation">`,
	}, []string{`class="field"`, "<form"})

	limited, _, _ := newTestSignup(t, "limits:\n  per_address: 1\n")
	testkit.Post(limited.Handler(), testkit.Form("alice", "alice@example.com"), nil)
	second := testkit.Post(limited.Handler(), testkit.Form("bob", "bob@example.com"), nil).Body.String()
	wantAll(t, second, []string{`<p class="alert">Too many signups have been tried recently. Try again later.</p>`}, nil)
}

// With password.method form, the password and its repeat are a field
// each, inside one group, and a wrong password marks both, with the
// message under the second.
func TestPageStructureOfThePasswordFields(t *testing.T) {
	cfg, err := config.Parse([]byte(testkit.LLDAPConfig + formMethod))
	if err != nil {
		t.Fatal(err)
	}
	s := mustNew(t, cfg, testkit.NewDirectory(), &testkit.Step{})
	wantAll(t, getForm(s), []string{
		`<div class="field-group" data-group="password">`,
		`<div class="field" data-field="password">`,
		`<div class="field" data-field="password_repeat">`,
	}, []string{"invalid"})
	f := testkit.Form("alice", "alice@example.com")
	f.Set("password", "long enough 1")
	f.Set("password_repeat", "something else")
	wantAll(t, testkit.Post(s.Handler(), f, nil).Body.String(), []string{
		`<div class="field invalid" data-field="password">`,
		`<div class="field invalid" data-field="password_repeat">`,
	}, nil)
}
