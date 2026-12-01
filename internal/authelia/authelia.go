// Package authelia is a client for the one Authelia endpoint the service
// uses: the start of its password reset, which emails a user a link to set
// a password.
package authelia

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// Client asks Authelia to email a user the link that lets them set a
// password: the request its own "Reset password?" page makes.
//
// Authelia builds the link from the address it was called at, so base must
// be the address people use, not an internal one. It answers OK whether or
// not it found the user, so that its reset page cannot be used to probe for
// usernames; an OK therefore means Authelia took the request, not that it
// sent mail.
type Client struct {
	base   string
	client *http.Client
}

// ErrResetLimited means Authelia refused the request under its rate limit,
// which counts every request from this service's address together.
var ErrResetLimited = errors.New("the reset request was refused by Authelia's rate limit")

func New(base string, client *http.Client) *Client {
	return &Client{base: base, client: client}
}

func (a *Client) StartReset(ctx context.Context, username string) error {
	body, _ := json.Marshal(map[string]string{"username": username})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.base+"/api/reset-password/identity/start", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := a.client.Do(req)
	if err != nil {
		return fmt.Errorf("Authelia: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests {
		return ErrResetLimited
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	var out struct {
		Status  string `json:"status"`
		Message string `json:"message"`
	}
	if resp.StatusCode == http.StatusOK && json.Unmarshal(raw, &out) == nil && out.Status == "KO" {
		// Authelia 4.39 answers KO, before looking up the user, when the
		// address it was called at matches no authelia_url in its session
		// cookie configuration (from source; seen in the live tests).
		return fmt.Errorf("Authelia refused the reset request: '%s'; check that Authelia's address, '%s', from authelia.url or else login_url, is an authelia_url in Authelia's session cookie configuration, port included", out.Message, a.base)
	}
	if resp.StatusCode != http.StatusOK || out.Status != "OK" {
		return fmt.Errorf("Authelia: status %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return nil
}

// Healthy checks that Authelia answers at base.
func (a *Client) Healthy(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.base+"/api/health", nil)
	if err != nil {
		return err
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return fmt.Errorf("Authelia at '%s': %w", a.base, err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("Authelia at '%s': /api/health answered status %d", a.base, resp.StatusCode)
	}
	return nil
}
