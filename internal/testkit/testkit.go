// Package testkit holds what the unit tests and the live tests share: an
// in-memory LLDAP and password step, configs built from a few lines of
// YAML, form posts, scripts that stand in for an installer's programs, and
// test photos.
package testkit

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"log/slog"
	"math/big"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MadReasonable/lldap-self-service/internal/command"
	"github.com/MadReasonable/lldap-self-service/internal/config"
	"github.com/MadReasonable/lldap-self-service/internal/directory"
)

// Directory is an in-memory LLDAP for the signup, cleanup and setup tests.
// Each refusal it makes is one the real LLDAP was seen to make.
type Directory struct {
	mu            sync.Mutex
	Accounts      map[string]directory.User
	GroupNames    map[string]int // by name as created, as LLDAP stores them
	Attrs         directory.AttributeSchemas
	FailAdd       error // AddUserToGroup fails with this
	FailDelete    error // DeleteUser fails with this
	Deleted       []string
	CreatedGroups []string
	AddedAttrs    []string // as name:TYPE
}

func NewDirectory() *Directory {
	return &Directory{
		Accounts:   map[string]directory.User{},
		GroupNames: map[string]int{"lldap_admin": 1},
		// LLDAP's schema always has its built-in attributes; this is the
		// one the service can be told to read.
		Attrs: directory.AttributeSchemas{config.CreationDate: {Name: config.CreationDate, Type: "DATE_TIME"}},
	}
}

func (f *Directory) UserExists(_ context.Context, id string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.Accounts[id]
	return ok, nil
}

func (f *Directory) EmailInUse(_ context.Context, email string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, u := range f.Accounts {
		if strings.EqualFold(u.Email, email) {
			return true, nil
		}
	}
	return false, nil
}

func (f *Directory) CreateUser(_ context.Context, n directory.NewUser) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.Accounts[n.ID]; ok {
		return errors.New("user exists")
	}
	u := n.AsUser(nil)
	if n.Avatar != nil {
		u.Attributes.Set("avatar", base64.StdEncoding.EncodeToString(n.Avatar)) // as LLDAP returns it
	}
	f.Accounts[n.ID] = u
	return nil
}

func (f *Directory) DeleteUser(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.FailDelete != nil {
		return f.FailDelete
	}
	if _, ok := f.Accounts[id]; !ok {
		return fmt.Errorf("no user '%s'", id)
	}
	delete(f.Accounts, id)
	f.Deleted = append(f.Deleted, id)
	return nil
}

func (f *Directory) Groups(context.Context) (directory.GroupIDs, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := directory.GroupIDs{}
	for name, id := range f.GroupNames {
		out.Add(name, id)
	}
	return out, nil
}

func (f *Directory) AddUserToGroup(_ context.Context, id string, group int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.FailAdd != nil {
		return f.FailAdd
	}
	for name, gid := range f.GroupNames {
		if gid == group {
			u := f.Accounts[id]
			u.Groups = append(u.Groups, name)
			f.Accounts[id] = u
			return nil
		}
	}
	return fmt.Errorf("no group %d", group)
}

func (f *Directory) Users(context.Context) ([]directory.User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []directory.User
	for _, u := range f.Accounts {
		out = append(out, u)
	}
	return out, nil
}

func (f *Directory) CreateGroup(_ context.Context, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	// LLDAP 0.6.3 refuses a second group whose name differs only in case.
	for existing := range f.GroupNames {
		if directory.SameName(existing, name) {
			return fmt.Errorf("group '%s' already exists", name)
		}
	}
	f.GroupNames[name] = len(f.GroupNames) + 1
	f.CreatedGroups = append(f.CreatedGroups, name)
	return nil
}

func (f *Directory) UserAttributes(context.Context) (directory.AttributeSchemas, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := directory.AttributeSchemas{}
	for _, s := range f.Attrs {
		out.Add(s)
	}
	return out, nil
}

func (f *Directory) AddUserAttribute(_ context.Context, name, typ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	// LLDAP 0.6.3 refuses a new attribute whose name has anything but
	// letters, digits and dashes.
	if !directory.AttributeNamePattern.MatchString(name) {
		return fmt.Errorf("Cannot create attribute with invalid name: '%s'", name)
	}
	f.Attrs.Add(directory.AttributeSchema{Name: name, Type: typ})
	f.AddedAttrs = append(f.AddedAttrs, name+":"+typ)
	return nil
}

// Step is a password step that records the users it ran for, and the
// password each was given, and answers with Message and Err.
type Step struct {
	mu        sync.Mutex
	Sent      []string
	Passwords []string
	Message   string
	Err       error
}

func (s *Step) Start(_ context.Context, in command.Input) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Err != nil {
		return s.Message, s.Err
	}
	s.Sent = append(s.Sent, in.User.ID)
	s.Passwords = append(s.Passwords, in.Password)
	return s.Message, nil
}

func (s *Step) Healthy(context.Context) error { return nil }

func DiscardLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// Config parses a config from YAML with the required connection keys
// filled in, so each test shows only the keys it is about.
func Config(t testing.TB, extra string) *config.Config {
	t.Helper()
	cfg, err := config.Parse([]byte(BaseConfig + extra))
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	return cfg
}

// LLDAPConfig is the LLDAP section every config needs, for a test that
// writes its own password section; BaseConfig adds the authelia method.
const LLDAPConfig = `
lldap:
  url: http://lldap.example:17170
  username: signup
  password_file: /dev/null
`

const BaseConfig = LLDAPConfig + `password:
  method: authelia
authelia:
  url: https://login.example.com
`

// SignupTime starts a config's signup section with the time attribute, which
// cleanup requires; a test adds further signup keys after it, indented.
const SignupTime = "signup:\n  time_attribute: signup-time\n"

// CustomForm names fields in other capitals than LLDAP's, which compares
// attribute names without regard to case.
const CustomForm = `signup:
  form:
    - field: mail
      label: Email
    - field: User_ID
      hint: ""
    - field: Nickname
      label: Nickname
      hint: What friends call you
    - field: shirt-size
      required: true
`

// Post posts form to h as a browser does, with header's headers.
func Post(h http.Handler, form url.Values, header map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for k, v := range header {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

// MultipartPost posts fields and, if photo is not nil, a file in the avatar
// field, as a browser does for a form with a file input.
func MultipartPost(h http.Handler, fields map[string]string, photo []byte) *httptest.ResponseRecorder {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for k, v := range fields {
		mw.WriteField(k, v)
	}
	if photo != nil {
		fw, _ := mw.CreateFormFile("avatar", "photo")
		fw.Write(photo)
	}
	mw.Close()
	r := httptest.NewRequest(http.MethodPost, "/", &body)
	r.Header.Set("Content-Type", mw.FormDataContentType())
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

// Form is a valid signup on the default form for username and email, with
// the required names filled in and no last name.
func Form(username, email string) url.Values {
	return url.Values{
		"user_id":      {username},
		"mail":         {email},
		"display_name": {"Test User"},
		"first_name":   {"Test"},
	}
}

// With is form v with one field changed.
func With(v url.Values, key, value string) url.Values {
	out := url.Values{}
	for k, vs := range v {
		out[k] = append([]string(nil), vs...)
	}
	out.Set(key, value)
	return out
}

// Values is a form of fields, one value each.
func Values(fields map[string]string) url.Values {
	v := url.Values{}
	for k, s := range fields {
		v.Set(k, s)
	}
	return v
}

// Script writes a shell script with body to a file of its own and returns
// a command that runs it with a timeout of a second.
func Script(t testing.TB, body string) command.Command {
	t.Helper()
	path := filepath.Join(t.TempDir(), "hook")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return command.Command{Argv: []string{path}, Timeout: time.Second}
}

// RecordingScript is a command that saves its input to a file and exits
// with status, and the path of that file.
func RecordingScript(t testing.TB, status int) (command.Command, string) {
	t.Helper()
	saved := filepath.Join(t.TempDir(), "input.json")
	return Script(t, fmt.Sprintf("cat > '%s'\nexit %d", saved, status)), saved
}

// ReadInput reads what a RecordingScript saved, or reports that it never ran.
func ReadInput(t testing.TB, saved string) (command.Input, bool) {
	t.Helper()
	raw, err := os.ReadFile(saved)
	if os.IsNotExist(err) {
		return command.Input{}, false
	}
	var in command.Input
	if err != nil || json.Unmarshal(raw, &in) != nil {
		t.Fatalf("reading the command's input: %v: %s", err, raw)
	}
	return in, true
}

// Hook is c as the config gives it, with onFailure.
func Hook(c command.Command, onFailure string) *config.HookConfig {
	return &config.HookConfig{
		CommandConfig: config.CommandConfig{Argv: c.Argv, Timeout: config.Duration(c.Timeout)},
		OnFailure:     onFailure,
	}
}

// Photo is a w by h image whose left half is red and right half blue, so a
// test can tell which way up a result is.
func Photo(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := color.RGBA{R: 255, A: 255}
			if x >= w/2 {
				c = color.RGBA{B: 255, A: 255}
			}
			img.SetRGBA(x, y, c)
		}
	}
	return img
}

// JPEG encodes img as a JPEG.
func JPEG(t testing.TB, img image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// Decoded decodes data, which must be a JPEG.
func Decoded(t testing.TB, data []byte) image.Image {
	t.Helper()
	img, format, err := image.Decode(bytes.NewReader(data))
	if err != nil || format != "jpeg" {
		t.Fatalf("result is not a JPEG: %s, %v", format, err)
	}
	return img
}

// Certificate writes a self-signed certificate for localhost and 127.0.0.1,
// and its key, as PEM files in a folder of the test's own, and returns
// their paths.
func Certificate(t testing.TB) (cert, key string) {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "localhost"},
		DNSNames:     []string{"localhost"},
		IPAddresses:  []net.IP{net.IPv4(127, 0, 0, 1)},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	cert, key = filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	if err := os.WriteFile(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(key, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		t.Fatal(err)
	}
	return cert, key
}
