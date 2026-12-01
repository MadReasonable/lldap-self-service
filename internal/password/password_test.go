package password

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MadReasonable/lldap-self-service/internal/authelia"
	"github.com/MadReasonable/lldap-self-service/internal/command"
	"github.com/MadReasonable/lldap-self-service/internal/config"
	"github.com/MadReasonable/lldap-self-service/internal/lldap"
	"github.com/MadReasonable/lldap-self-service/internal/testkit"
)

// backends is an Authelia and an LLDAP that answer the requests the
// password step makes, as they do when all is well, and record the paths
// they were asked for.
func backends(t *testing.T) (*authelia.Client, *lldap.Client, *[]string) {
	t.Helper()
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.EscapedPath())
		switch {
		case r.URL.Path == "/api/health":
		case r.URL.Path == "/api/reset-password/identity/start":
			w.Write([]byte(`{"status":"OK"}`))
		case strings.HasPrefix(r.URL.Path, "/auth/reset/step1/"):
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return authelia.New(srv.URL, srv.Client()), lldap.New(srv.URL, "signup", "secret", srv.Client()), &paths
}

func input(id string) command.Input {
	return command.Input{Event: "signup.password", User: command.InputUser{ID: id}}
}

// New picks the step password.method names, and each step asks its backend
// for the new user's reset, or runs the program, or does nothing.
func TestNewRunsTheConfiguredMethod(t *testing.T) {
	for _, tc := range []struct {
		password string
		want     string // the request the step makes, or "" for none
	}{
		{"password:\n  method: authelia\nauthelia:\n  url: https://login.example.com\n", "/api/reset-password/identity/start"},
		{"password:\n  method: lldap\n", "/auth/reset/step1/alice"},
		{"password:\n  method: none\n", ""},
	} {
		cfg, err := config.Parse([]byte(testkit.LLDAPConfig + tc.password))
		if err != nil {
			t.Fatal(err)
		}
		a, l, paths := backends(t)
		message, err := New(cfg, l, a).Start(context.Background(), input("alice"))
		if err != nil || message != "" {
			t.Errorf("%s: message '%s', err %v", cfg.Password.Method, message, err)
		}
		got := strings.Join(*paths, " ")
		if got != tc.want {
			t.Errorf("%s: requests '%s', want '%s'", cfg.Password.Method, got, tc.want)
		}
	}
}

// The command method runs the program with the signup as input, and passes
// on its message.
func TestCommandMethod(t *testing.T) {
	c, saved := testkit.RecordingScript(t, 0)
	cfg := testkit.Config(t, "")
	cfg.Password = config.PasswordConfig{Method: config.MethodCommand, CommandConfig: config.CommandConfig{Argv: c.Argv, Timeout: config.Duration(c.Timeout)}}
	step := New(cfg, nil, nil)
	if _, err := step.Start(context.Background(), input("alice")); err != nil {
		t.Fatal(err)
	}
	if in, ran := testkit.ReadInput(t, saved); !ran || in.Event != "signup.password" || in.User.ID != "alice" {
		t.Errorf("program input %+v (ran %v)", in, ran)
	}

	speaker := testkit.Script(t, "echo 'Your password is on its way by post.'")
	cfg.Password.Argv = speaker.Argv
	if message, err := New(cfg, nil, nil).Start(context.Background(), input("bob")); err != nil || message != "Your password is on its way by post." {
		t.Errorf("message '%s' (%v), want the program's first line", message, err)
	}
}

// Healthy checks what each method needs: Authelia answering, LLDAP's reset
// being on, the program existing, and nothing for none.
func TestHealthy(t *testing.T) {
	a, l, paths := backends(t)
	ctx := context.Background()
	if err := (autheliaStep{a}).Healthy(ctx); err != nil || (*paths)[0] != "/api/health" {
		t.Errorf("authelia: %v, requests %v", err, *paths)
	}
	if err := (lldapStep{l}).Healthy(ctx); err != nil || !strings.HasPrefix((*paths)[1], "/auth/reset/step1/") {
		t.Errorf("lldap: %v, requests %v", err, *paths)
	}
	if err := (commandStep{testkit.Script(t, "exit 0")}).Healthy(ctx); err != nil {
		t.Errorf("command, program present: %v", err)
	}
	missing := commandStep{command.Command{Argv: []string{"/nonexistent/send-welcome"}}}
	if err := missing.Healthy(ctx); err == nil || !strings.Contains(err.Error(), "password.command '/nonexistent/send-welcome'") {
		t.Errorf("command, program missing: %v, want the program named", err)
	}
	if err := (noneStep{}).Healthy(ctx); err != nil {
		t.Errorf("none: %v", err)
	}
}

// setter records the password it is asked to set, as LLDAP's LDAP port
// would set it.
type setter struct {
	id, password string
	err          error
}

func (s *setter) SetPassword(_ context.Context, id, password string) error {
	s.id, s.password = id, password
	return s.err
}

func (s *setter) Check(context.Context) error { return s.err }

// The form method sets the password the person typed for the new user, and
// passes on a failure, which on_failure then handles.
func TestFormMethod(t *testing.T) {
	cfg, err := config.Parse([]byte(testkit.LLDAPConfig + "  ldap_url: ldap://127.0.0.1:3890\npassword:\n  method: form\n"))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := New(cfg, lldap.New("http://lldap.example", "signup", "secret", nil), nil).(formStep); !ok {
		t.Fatal("password.method form did not give the form step")
	}

	ldap := &setter{}
	in := input("alice")
	in.Password = "correct horse battery"
	if message, err := (formStep{ldap}).Start(context.Background(), in); err != nil || message != "" {
		t.Errorf("message '%s', err %v", message, err)
	}
	if ldap.id != "alice" || ldap.password != "correct horse battery" {
		t.Errorf("set the password of '%s' to '%s'", ldap.id, ldap.password)
	}

	ldap.err = errors.New("LDAP port refused")
	if _, err := (formStep{ldap}).Start(context.Background(), in); !errors.Is(err, ldap.err) {
		t.Errorf("err %v, want the LDAP port's", err)
	}
	if err := (formStep{ldap}).Healthy(context.Background()); !errors.Is(err, ldap.err) {
		t.Errorf("Healthy: %v, want the LDAP port's", err)
	}
}
