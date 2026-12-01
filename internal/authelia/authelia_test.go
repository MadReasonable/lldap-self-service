package authelia

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAutheliaStartReset(t *testing.T) {
	var status int
	var reply string
	var gotUser string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/reset-password/identity/start" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		var body struct{ Username string }
		json.NewDecoder(r.Body).Decode(&body)
		gotUser = body.Username
		w.WriteHeader(status)
		w.Write([]byte(reply))
	}))
	defer srv.Close()
	a := New(srv.URL, srv.Client())
	ctx := context.Background()

	status, reply = 200, `{"status":"OK"}`
	if err := a.StartReset(ctx, "alice"); err != nil || gotUser != "alice" {
		t.Errorf("OK: err %v, user '%s'", err, gotUser)
	}
	status, reply = 200, `{"status":"KO","message":"Operation failed."}`
	if err := a.StartReset(ctx, "alice"); err == nil || !strings.Contains(err.Error(), "Operation failed") || !strings.Contains(err.Error(), "authelia_url") {
		t.Errorf("KO: err %v, want Authelia's message and what to check", err)
	}
	status, reply = 429, ``
	if err := a.StartReset(ctx, "alice"); !errors.Is(err, ErrResetLimited) {
		t.Errorf("429: err %v", err)
	}
}
