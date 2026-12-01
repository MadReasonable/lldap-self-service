package signup

import (
	"encoding/base64"
	"net/http"
	"strings"
	"testing"

	"github.com/MadReasonable/lldap-self-service/internal/testkit"
)

// Tests of a form with a photo field.

const avatarForm = `signup:
  form:
    - field: user_id
    - field: mail
    - field: avatar
`

func TestSignupWithAvatar(t *testing.T) {
	s, dir, _ := newTestSignup(t, avatarForm)
	h := s.Handler()

	// The form uploads a file, and the photo is optional.
	w := testkit.MultipartPost(h, map[string]string{"user_id": "erin", "mail": "erin@example.com"}, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("without a photo: status %d, body:\n%s", w.Code, w.Body)
	}
	if got := dir.Accounts["erin"].Attributes.Get("avatar"); got != nil {
		t.Error("an avatar was set though none was uploaded")
	}

	w = testkit.MultipartPost(h, map[string]string{"user_id": "finn", "mail": "finn@example.com"}, testkit.JPEG(t, testkit.Photo(1600, 1200)))
	if w.Code != http.StatusOK {
		t.Fatalf("with a photo: status %d, body:\n%s", w.Code, w.Body)
	}
	got := dir.Accounts["finn"].Attributes.Get("avatar")
	if len(got) != 1 {
		t.Fatalf("avatar = %d values, want 1", len(got))
	}
	raw, err := base64.StdEncoding.DecodeString(got[0])
	if err != nil {
		t.Fatalf("avatar is not base64: %v", err)
	}
	if b := testkit.Decoded(t, raw).Bounds(); b.Dx() != 512 || b.Dy() != 384 {
		t.Errorf("stored avatar is %dx%d, want 512x384", b.Dx(), b.Dy())
	}

	w = testkit.MultipartPost(h, map[string]string{"user_id": "gail", "mail": "gail@example.com"}, []byte("not a photo"))
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "Choose a JPEG or PNG photo.") {
		t.Errorf("a file that is not a photo: status %d", w.Code)
	}
	if _, ok := dir.Accounts["gail"]; ok {
		t.Error("a user was created from a refused photo")
	}
}

func TestAvatarFormPage(t *testing.T) {
	s, _, _ := newTestSignup(t, avatarForm)
	body := testkit.MultipartPost(s.Handler(), map[string]string{"user_id": "x"}, nil).Body.String()
	for _, want := range []string{
		`enctype="multipart/form-data"`,
		`<input id="avatar" name="avatar" type="file" accept="image/jpeg,image/png">`,
		`<label for="avatar">Photo <span class="hint">(JPEG or PNG)</span></label>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %s; body:\n%s", want, body)
		}
	}
}
