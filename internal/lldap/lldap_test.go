package lldap

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/MadReasonable/lldap-self-service/internal/directory"
)

// fakeLLDAPServer answers sign-ins and GraphQL requests the way LLDAP 0.6.3
// does, refusing the first token it issued once revoked is set.
func fakeLLDAPServer(t *testing.T, revoked *atomic.Bool, logins *atomic.Int32, graphql func(query string, vars map[string]any) any) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/auth/simple/login":
			var body struct{ Username, Password string }
			json.NewDecoder(r.Body).Decode(&body)
			if body.Username != "signup" || body.Password != "secret" {
				http.Error(w, "Invalid credentials", http.StatusUnauthorized)
				return
			}
			n := logins.Add(1)
			json.NewEncoder(w).Encode(map[string]string{"token": "token-" + string(rune('0'+n)), "refreshToken": "r"})
		case "/api/graphql":
			if r.Header.Get("Authorization") == "Bearer token-1" && revoked.Load() {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			var body struct {
				Query     string         `json:"query"`
				Variables map[string]any `json:"variables"`
			}
			json.NewDecoder(r.Body).Decode(&body)
			json.NewEncoder(w).Encode(graphql(body.Query, body.Variables))
		default:
			http.NotFound(w, r)
		}
	}))
}

func TestLLDAPKeepsAndRenewsToken(t *testing.T) {
	var revoked atomic.Bool
	var logins atomic.Int32
	srv := fakeLLDAPServer(t, &revoked, &logins, func(q string, _ map[string]any) any {
		return map[string]any{"data": map[string]any{"groups": []map[string]any{{"id": 3, "displayName": "pending"}}}}
	})
	defer srv.Close()
	c := New(srv.URL, "signup", "secret", srv.Client())
	ctx := context.Background()

	for range 3 {
		groups, err := c.Groups(ctx)
		if err != nil || groups["pending"] != 3 {
			t.Fatalf("groups %v, err %v", groups, err)
		}
	}
	if logins.Load() != 1 {
		t.Errorf("%d sign-ins for 3 requests, want 1", logins.Load())
	}
	revoked.Store(true)
	if _, err := c.Groups(ctx); err != nil {
		t.Fatalf("after the token was refused: %v", err)
	}
	if logins.Load() != 2 {
		t.Errorf("%d sign-ins, want 2 after the token was refused", logins.Load())
	}
}

func TestLLDAPReportsErrors(t *testing.T) {
	var revoked atomic.Bool
	var logins atomic.Int32
	srv := fakeLLDAPServer(t, &revoked, &logins, func(q string, vars map[string]any) any {
		return map[string]any{"data": nil, "errors": []map[string]string{{"message": "Entity not found"}}}
	})
	defer srv.Close()

	c := New(srv.URL, "signup", "secret", srv.Client())
	if err := c.DeleteUser(context.Background(), "nobody"); err == nil || !strings.Contains(err.Error(), "Entity not found") {
		t.Errorf("err = %v", err)
	}
	bad := New(srv.URL, "signup", "wrong", srv.Client())
	if _, err := bad.Groups(context.Background()); err == nil || !strings.Contains(err.Error(), "status 401") {
		t.Errorf("wrong password: err = %v", err)
	}
}

func TestLLDAPCreateUserRequest(t *testing.T) {
	var revoked atomic.Bool
	var logins atomic.Int32
	var got map[string]any
	srv := fakeLLDAPServer(t, &revoked, &logins, func(q string, vars map[string]any) any {
		got = vars
		return map[string]any{"data": map[string]any{"createUser": map[string]string{"id": "alice"}}}
	})
	defer srv.Close()
	c := New(srv.URL, "signup", "secret", srv.Client())
	err := c.CreateUser(context.Background(), directory.NewUser{
		ID:          "alice",
		Email:       "a@example.com",
		DisplayName: "Alice A",
		FirstName:   "Alice",
		Attributes:  map[string]string{"signup-time": "2026-12-01T00:00:00Z"},
	})
	if err != nil {
		t.Fatal(err)
	}
	u := got["u"].(map[string]any)
	if u["id"] != "alice" || u["email"] != "a@example.com" || u["displayName"] != "Alice A" {
		t.Errorf("input %v", u)
	}
	attrs := map[string]string{}
	for _, a := range u["attributes"].([]any) {
		m := a.(map[string]any)
		attrs[m["name"].(string)] = m["value"].([]any)[0].(string)
	}
	want := map[string]string{"first_name": "Alice", "signup-time": "2026-12-01T00:00:00Z"}
	if len(attrs) != len(want) || attrs["first_name"] != want["first_name"] || attrs["signup-time"] != want["signup-time"] {
		t.Errorf("attributes %v, want %v; an empty last name should not be sent", attrs, want)
	}
}

// LLDAP's reset answers as LLDAP 0.6.3 does, from source: 200 with no body
// whether or not it found the user, 404 with the reset turned off, and 500
// with the reason if it could not send the email.
func TestLLDAPReset(t *testing.T) {
	var gotPath string
	var status int
	enabled := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.EscapedPath()
		if !enabled || r.Method != http.MethodPost || !strings.HasPrefix(r.URL.Path, "/auth/reset/step1/") {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "" {
			t.Error("the reset request carried a token; LLDAP's reset needs no sign-in")
		}
		w.WriteHeader(status)
		if status == 500 {
			w.Write([]byte("Could not send email: connection refused"))
		}
	}))
	defer srv.Close()
	c := New(srv.URL, "signup", "secret", srv.Client())
	ctx := context.Background()

	status = 200
	if err := c.StartReset(ctx, "alice"); err != nil || gotPath != "/auth/reset/step1/alice" {
		t.Errorf("OK: err %v, path '%s'", err, gotPath)
	}
	if err := c.ResetEnabled(ctx); err != nil || gotPath != "/auth/reset/step1/lldap-self-service%20check@example.invalid" {
		t.Errorf("check: err %v, path '%s'; want the check user, escaped", err, gotPath)
	}
	status = 500
	if err := c.StartReset(ctx, "alice"); err == nil || !strings.Contains(err.Error(), "Could not send email") {
		t.Errorf("500: err %v, want LLDAP's reason", err)
	}
	enabled = false
	if err := c.ResetEnabled(ctx); err == nil || !strings.Contains(err.Error(), "enable_password_reset") {
		t.Errorf("turned off: err %v, want what to turn on", err)
	}
}
