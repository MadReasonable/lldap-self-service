package signup

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MadReasonable/lldap-self-service/internal/testkit"
)

// The page shows the fields in the order listed, with their labels, hints
// in parentheses, and only the ones listed.
func TestFormShowsConfiguredFields(t *testing.T) {
	s, _, _ := newTestSignup(t, testkit.CustomForm)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
	body := w.Body.String()
	last := -1
	for _, want := range []string{
		`<label for="mail">Email <span class="hint">(Password link is sent here)</span></label>`,
		`<input id="mail" name="mail" type="email"`,
		`<label for="user_id">Username</label>`,
		`<label for="nickname">Nickname <span class="hint">(What friends call you)</span></label>`,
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
