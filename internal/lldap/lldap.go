// Package lldap is a client for LLDAP's GraphQL API, which the service uses
// to create, read and delete users, groups and attributes, and for LLDAP's
// own password reset.
package lldap

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/MadReasonable/lldap-self-service/internal/directory"
)

// Client calls LLDAP's GraphQL API, signed in as an LLDAP admin, since only
// admins can create and delete users.
//
// Each sign-in at /auth/simple/login also stores a refresh token in LLDAP's
// database, so the client keeps the token it gets, which LLDAP makes valid
// for a day, and signs in again only when it expires or is refused.
type Client struct {
	base     string
	username string
	password string
	client   *http.Client
	now      func() time.Time

	mu      sync.Mutex
	token   string
	expires time.Time
}

// LLDAP 0.6.3 issues tokens valid for a day; the client renews an hour early.
const lldapTokenLife = 23 * time.Hour

func New(base, username, password string, client *http.Client) *Client {
	return &Client{base: base, username: username, password: password, client: client, now: time.Now}
}

var errUnauthorized = errors.New("LLDAP refused the token")

func (c *Client) signIn(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.token != "" && c.now().Before(c.expires) {
		return c.token, nil
	}
	body, _ := json.Marshal(map[string]string{"username": c.username, "password": c.password})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/auth/simple/login", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("signing in to LLDAP: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return "", fmt.Errorf("signing in to LLDAP as '%s': status %d: %s", c.username, resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	var out struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || out.Token == "" {
		return "", fmt.Errorf("signing in to LLDAP: no token in the response")
	}
	c.token = out.Token
	c.expires = c.now().Add(lldapTokenLife)
	return c.token, nil
}

func (c *Client) forgetToken(token string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.token == token {
		c.token = ""
	}
}

// query runs one GraphQL request, signing in again once if LLDAP refuses the
// kept token, as it does after LLDAP restarts with a new JWT secret.
func (c *Client) query(ctx context.Context, q string, vars map[string]any, out any) error {
	for attempt := 0; ; attempt++ {
		token, err := c.signIn(ctx)
		if err != nil {
			return err
		}
		err = c.post(ctx, token, q, vars, out)
		if errors.Is(err, errUnauthorized) && attempt == 0 {
			c.forgetToken(token)
			continue
		}
		return err
	}
}

func (c *Client) post(ctx context.Context, token, q string, vars map[string]any, out any) error {
	body, err := json.Marshal(map[string]any{"query": q, "variables": vars})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/api/graphql", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := c.client.Do(req)
	if err != nil {
		return fmt.Errorf("LLDAP: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		return errUnauthorized
	}
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("LLDAP: status %d: %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	var envelope struct {
		Data   json.RawMessage `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&envelope); err != nil {
		return fmt.Errorf("LLDAP: reading the response: %w", err)
	}
	if len(envelope.Errors) > 0 {
		msgs := make([]string, len(envelope.Errors))
		for i, e := range envelope.Errors {
			msgs[i] = e.Message
		}
		return fmt.Errorf("LLDAP: %s", strings.Join(msgs, "; "))
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(envelope.Data, out)
}

type gqlUser struct {
	ID          string `json:"id"`
	Email       string `json:"email"`
	DisplayName string `json:"displayName"`
	Groups      []struct {
		DisplayName string `json:"displayName"`
	} `json:"groups"`
	Attributes []struct {
		Name  string   `json:"name"`
		Value []string `json:"value"`
	} `json:"attributes"`
}

func (g gqlUser) user() directory.User {
	u := directory.User{ID: g.ID, Email: g.Email, DisplayName: g.DisplayName, Attributes: directory.AttributeValues{}}
	for _, grp := range g.Groups {
		u.Groups = append(u.Groups, grp.DisplayName)
	}
	for _, a := range g.Attributes {
		u.Attributes.Set(a.Name, a.Value...)
	}
	return u
}

const userFields = `id email displayName groups { displayName } attributes { name value }`

// findUsers returns the users whose field equals value; field is one of
// LLDAP's filter names, such as 'user_id' or 'mail'.
func (c *Client) findUsers(ctx context.Context, field, value string) ([]directory.User, error) {
	var out struct {
		Users []gqlUser `json:"users"`
	}
	q := `query($f: RequestFilter) { users(filters: $f) { ` + userFields + ` } }`
	vars := map[string]any{"f": map[string]any{"eq": map[string]string{"field": field, "value": value}}}
	if err := c.query(ctx, q, vars, &out); err != nil {
		return nil, err
	}
	users := make([]directory.User, len(out.Users))
	for i, g := range out.Users {
		users[i] = g.user()
	}
	return users, nil
}

func (c *Client) UserExists(ctx context.Context, id string) (bool, error) {
	users, err := c.findUsers(ctx, "user_id", id)
	return len(users) > 0, err
}

func (c *Client) EmailInUse(ctx context.Context, email string) (bool, error) {
	users, err := c.findUsers(ctx, "mail", email)
	return len(users) > 0, err
}

// Users returns every user, with groups and attributes.
func (c *Client) Users(ctx context.Context) ([]directory.User, error) {
	var out struct {
		Users []gqlUser `json:"users"`
	}
	if err := c.query(ctx, `query { users { `+userFields+` } }`, nil, &out); err != nil {
		return nil, err
	}
	users := make([]directory.User, len(out.Users))
	for i, g := range out.Users {
		users[i] = g.user()
	}
	return users, nil
}

// CreateUser sends the names as LLDAP's built-in first_name and last_name
// attributes, since LLDAP 0.6.3 deprecates its firstName and lastName
// fields in favor of them.
func (c *Client) CreateUser(ctx context.Context, u directory.NewUser) error {
	attrs := []map[string]any{}
	add := func(name, value string) {
		attrs = append(attrs, map[string]any{"name": name, "value": []string{value}})
	}
	if u.FirstName != "" {
		add("first_name", u.FirstName)
	}
	if u.LastName != "" {
		add("last_name", u.LastName)
	}
	if u.Avatar != nil {
		// LLDAP takes a JPEG photo as base64.
		add("avatar", base64.StdEncoding.EncodeToString(u.Avatar))
	}
	for name, value := range u.Attributes {
		add(name, value)
	}
	input := map[string]any{"id": u.ID, "email": u.Email, "displayName": u.DisplayName, "attributes": attrs}
	q := `mutation($u: CreateUserInput!) { createUser(user: $u) { id } }`
	return c.query(ctx, q, map[string]any{"u": input}, nil)
}

func (c *Client) DeleteUser(ctx context.Context, id string) error {
	q := `mutation($id: String!) { deleteUser(userId: $id) { ok } }`
	return c.query(ctx, q, map[string]any{"id": id}, nil)
}

// User returns the user with that ID, with groups and attributes, or an
// error if LLDAP has none.
func (c *Client) User(ctx context.Context, id string) (directory.User, error) {
	users, err := c.findUsers(ctx, "user_id", id)
	if err != nil {
		return directory.User{}, err
	}
	if len(users) != 1 {
		return directory.User{}, fmt.Errorf("LLDAP has no user '%s'", id)
	}
	return users[0], nil
}

// DeleteGroup deletes the group with that ID; Groups gives a group's ID.
func (c *Client) DeleteGroup(ctx context.Context, id int) error {
	q := `mutation($g: Int!) { deleteGroup(groupId: $g) { ok } }`
	return c.query(ctx, q, map[string]any{"g": id}, nil)
}

// Groups returns every group's ID, found by name as LLDAP finds it.
func (c *Client) Groups(ctx context.Context) (directory.GroupIDs, error) {
	var out struct {
		Groups []struct {
			ID          int    `json:"id"`
			DisplayName string `json:"displayName"`
		} `json:"groups"`
	}
	if err := c.query(ctx, `query { groups { id displayName } }`, nil, &out); err != nil {
		return nil, err
	}
	groups := make(directory.GroupIDs, len(out.Groups))
	for _, g := range out.Groups {
		groups.Add(g.DisplayName, g.ID)
	}
	return groups, nil
}

func (c *Client) AddUserToGroup(ctx context.Context, id string, group int) error {
	q := `mutation($u: String!, $g: Int!) { addUserToGroup(userId: $u, groupId: $g) { ok } }`
	return c.query(ctx, q, map[string]any{"u": id, "g": group}, nil)
}

func (c *Client) CreateGroup(ctx context.Context, name string) error {
	q := `mutation($n: String!) { createGroup(name: $n) { id } }`
	return c.query(ctx, q, map[string]any{"n": name}, nil)
}

// UserAttributes returns LLDAP's user attribute schema, found by name as
// LLDAP finds it.
func (c *Client) UserAttributes(ctx context.Context) (directory.AttributeSchemas, error) {
	var out struct {
		Schema struct {
			UserSchema struct {
				Attributes []struct {
					Name          string `json:"name"`
					AttributeType string `json:"attributeType"`
				} `json:"attributes"`
			} `json:"userSchema"`
		} `json:"schema"`
	}
	q := `query { schema { userSchema { attributes { name attributeType } } } }`
	if err := c.query(ctx, q, nil, &out); err != nil {
		return nil, err
	}
	attrs := directory.AttributeSchemas{}
	for _, a := range out.Schema.UserSchema.Attributes {
		attrs.Add(directory.AttributeSchema{Name: a.Name, Type: a.AttributeType})
	}
	return attrs, nil
}

// AddUserAttribute adds a single-valued user attribute that users can
// neither see nor change, since only admins and this service set it.
func (c *Client) AddUserAttribute(ctx context.Context, name, typ string) error {
	q := `mutation($n: String!, $t: AttributeType!) {
		addUserAttribute(name: $n, attributeType: $t, isList: false, isVisible: false, isEditable: false) { ok }
	}`
	return c.query(ctx, q, map[string]any{"n": name, "t": typ}, nil)
}

// StartReset asks LLDAP to email a user the link to its own password reset
// page, as its "Forgot your password?" link does. LLDAP sends the email
// with its own SMTP settings, and builds the link from its own http_url
// setting, so lldap.url may be an internal address. The request needs no
// sign-in, and LLDAP answers OK whether or not it found the user, so an OK
// means LLDAP took the request (LLDAP 0.6.3, from source).
func (c *Client) StartReset(ctx context.Context, id string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/auth/reset/step1/"+url.PathEscape(id), nil)
	if err != nil {
		return err
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return fmt.Errorf("LLDAP: %w", err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
		return nil
	case http.StatusNotFound:
		// LLDAP 0.6.3 answers 404 to a reset unless
		// smtp_options.enable_password_reset is on (from source).
		return fmt.Errorf("LLDAP at '%s' has its password reset turned off; turn on smtp_options.enable_password_reset in LLDAP's config, or choose another password.method", c.base)
	}
	msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	return fmt.Errorf("LLDAP password reset: status %d: %s", resp.StatusCode, strings.TrimSpace(string(msg)))
}

// resetCheckUser is a user ID no user can have, since LLDAP looks a reset
// up by user ID or email and this is neither a username the form accepts
// nor an address that can receive mail (RFC 2606). A reset for it shows
// whether LLDAP's password reset is on without sending anything.
const resetCheckUser = "lldap-self-service check@example.invalid"

// ResetEnabled checks that LLDAP's password reset is on, which StartReset
// needs.
func (c *Client) ResetEnabled(ctx context.Context) error {
	return c.StartReset(ctx, resetCheckUser)
}
