// Package config reads the service's config file and checks everything that
// can be checked without LLDAP: each value, and how the signup, password,
// cleanup and hook settings fit together.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/MadReasonable/lldap-self-service/internal/command"
	"github.com/MadReasonable/lldap-self-service/internal/directory"
	"github.com/MadReasonable/lldap-self-service/internal/pending"
)

// Config is the service's configuration file. Every setting lives here, so
// the file is the one place to read what an installation does.
type Config struct {
	Listen         string         `yaml:"listen"`
	TLS            TLSConfig      `yaml:"tls"`
	TrustedProxies []string       `yaml:"trusted_proxies"`
	Page           PageConfig     `yaml:"page"`
	LLDAP          LLDAPConfig    `yaml:"lldap"`
	Password       PasswordConfig `yaml:"password"`
	Authelia       AutheliaConfig `yaml:"authelia"`
	LoginURL       string         `yaml:"login_url"`
	Limits         LimitsConfig   `yaml:"limits"`
	Signup         SignupConfig   `yaml:"signup"`
	Cleanup        CleanupConfig  `yaml:"cleanup"`
	Hooks          HooksConfig    `yaml:"hooks"`

	// Filled in by Complete from the fields above, and read through the
	// methods below, so only Complete sets them.
	proxies []netip.Prefix
	fields  []Field
	rule    pending.Rule

	// written is the file as Parse read it, which Show uses to tell a value
	// the file gives from a default; nil for a config built in code.
	written *yaml.Node
}

// Proxies is trusted_proxies, parsed.
func (c *Config) Proxies() []netip.Prefix { return c.proxies }

// Fields is the form's fields, in page order: signup.form, or the default
// form, with defaults filled in.
func (c *Config) Fields() []Field { return c.fields }

// Rule is the pending rule cleanup uses; it has no conditions with cleanup
// off, since a rule is then ignored.
func (c *Config) Rule() pending.Rule { return c.rule }

// TLSConfig is HTTPS for the form, served by the service itself, so it
// needs no proxy in front for TLS. The certificate and key are read when
// serve starts and on each SIGHUP, not here, so show-config and a config
// check work without access to the key.
type TLSConfig struct {
	// Cert and Key are PEM files: the certificate, with any intermediate
	// certificates after it, and its private key. A relative path is
	// relative to the config file's folder.
	Cert string `yaml:"cert"`
	Key  string `yaml:"key"`
	// Serve is both, plain HTTP and HTTPS; https, with a plain request
	// redirected to HTTPS; or http, plain HTTP only even with a
	// certificate. It defaults to both with a certificate, and to http
	// without one.
	Serve string `yaml:"serve"`
	// Listen gives HTTPS an address of its own, leaving listen to plain
	// HTTP; left out, HTTPS shares listen, told apart from plain HTTP by
	// each connection's first byte.
	Listen string `yaml:"listen"`
}

// What TLSConfig.Serve takes.
const (
	ServeBoth  = "both"
	ServeHTTPS = "https"
	ServeHTTP  = "http"
)

// ServesTLS reports whether the form is served over HTTPS at all.
func (t TLSConfig) ServesTLS() bool { return t.Serve != ServeHTTP }

// HTTPSAddress is the address HTTPS is served on, when ServesTLS: tls.listen,
// or listen, which then serves both.
func (c *Config) HTTPSAddress() string {
	if c.TLS.Listen != "" {
		return c.TLS.Listen
	}
	return c.Listen
}

type LLDAPConfig struct {
	URL          string `yaml:"url"`
	Username     string `yaml:"username"`
	PasswordFile string `yaml:"password_file"`
	// LDAPURL is LLDAP's LDAP port, ldap:// or ldaps://, which only
	// password.method form uses: LLDAP takes a password in plain form only
	// over LDAP, and runs OPAQUE itself, while its web API takes only
	// OPAQUE messages.
	LDAPURL string `yaml:"ldap_url"`
}

// The password step's methods (see package password).
const (
	MethodAuthelia = "authelia"
	MethodLLDAP    = "lldap"
	MethodCommand  = "command"
	MethodForm     = "form"
	MethodNone     = "none"
)

// PasswordConfig chooses the password step, which gives a new user a way to
// set their password, and what a failure of it does.
type PasswordConfig struct {
	Method        string `yaml:"method"`
	CommandConfig `yaml:",inline"`
	// OnFailure is undo, to delete the new user so the person can try
	// again, or keep, to leave the user without a way to set a password.
	OnFailure string `yaml:"on_failure"`
}

// CommandConfig is a program the config runs, as the password step or a
// hook: the program and its arguments, as a list, and how long it may run.
type CommandConfig struct {
	Argv    []string `yaml:"command"`
	Timeout Duration `yaml:"timeout"`
}

// DefaultCommandTimeout bounds a program whose config gives no timeout, so
// one that hangs cannot hold a signup or a cleanup run forever.
const DefaultCommandTimeout = 30 * time.Second

// complete checks a program's config and fills in its timeout; key is
// where it is in the config, for errors.
func (c *CommandConfig) complete(key string) error {
	if len(c.Argv) == 0 || c.Argv[0] == "" {
		return fmt.Errorf("%s.command is required: the program to run, and its arguments, as a list", key)
	}
	if c.Timeout == 0 {
		c.Timeout = Duration(DefaultCommandTimeout)
	}
	return nil
}

// Command is the program as the service runs it.
func (c CommandConfig) Command() command.Command {
	return command.Command{Argv: c.Argv, Timeout: time.Duration(c.Timeout)}
}

// AutheliaConfig is needed only by the authelia password method.
type AutheliaConfig struct {
	URL string `yaml:"url"`
}

// HooksConfig is the commands run before and after each signup and each
// user a cleanup deletes.
type HooksConfig struct {
	Signup  HookPair `yaml:"signup"`
	Cleanup HookPair `yaml:"cleanup"`
}

type HookPair struct {
	Pre  *HookConfig `yaml:"pre"`
	Post *HookConfig `yaml:"post"`
}

type HookConfig struct {
	CommandConfig `yaml:",inline"`
	// OnFailure is allowed only on hooks.signup.post: undo deletes the new
	// user, keep leaves them. A pre hook's failure always stops what it
	// comes before, and a cleanup post hook runs after the user is gone.
	OnFailure string `yaml:"on_failure"`
}

// What a failed step does to the user a signup has created.
const (
	OnFailureUndo = "undo"
	OnFailureKeep = "keep"
)

// LimitsConfig caps how many signups are attempted in a sliding window, per
// client address and in total, so a script cannot fill the directory.
type LimitsConfig struct {
	Window     Duration `yaml:"window"`
	PerAddress int      `yaml:"per_address"`
	Total      int      `yaml:"total"`
}

// SignupConfig is the signup form's fields, and what a new user gets besides
// what they typed into them. With none of it set, the form is the default
// one, and a signup needs nothing in LLDAP beyond its built-in attributes.
type SignupConfig struct {
	// Form lists the form's fields in page order; nil is the default form.
	Form []FieldConfig `yaml:"form"`
	// TimeAttribute names the attribute cleanup counts a user's age from, so
	// cleanup requires it. It is an attribute of the installer's own, in
	// which a signup records its time, or creationDate, which LLDAP sets on
	// every user; "" records no time.
	TimeAttribute string            `yaml:"time_attribute"`
	Groups        []string          `yaml:"groups"`
	Attributes    map[string]string `yaml:"attributes"`
}

// CreationDate is LLDAP's built-in attribute for when a user was created.
// As signup.time_attribute it gives cleanup an age with no change to
// LLDAP's schema, but every user has it, accounts made by hand included, so
// it does not mark which users signed up.
const CreationDate = "creation_date"

// RecordsTime reports whether a signup itself records its time, in an
// attribute that setup-lldap creates: true unless there is no time
// attribute, or it is LLDAP's own.
func (s SignupConfig) RecordsTime() bool {
	return s.TimeAttribute != "" && !directory.SameName(s.TimeAttribute, CreationDate)
}

type CleanupConfig struct {
	After   Age            `yaml:"after"`
	Pending *PendingConfig `yaml:"pending"`
}

type PendingConfig struct {
	Match string   `yaml:"match"`
	If    []string `yaml:"if"`
}

// Defaults for keys the file leaves out.
const (
	defaultListen     = "127.0.0.1:8080"
	defaultWindow     = time.Hour
	defaultPerAddress = 3
	defaultTotal      = 20
)

// Load reads the file at path strictly, so an unknown or misspelled key
// is an error rather than a setting that silently does nothing.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	c, err := Parse(data)
	if err != nil {
		return nil, err
	}
	// The certificate's paths are relative to the config file, wherever the
	// service is started from, as a deployment keeps them side by side.
	// A page's text files, the stylesheet, the icons and the assets
	// directory are relative to it for the same reason.
	files := []*string{&c.TLS.Cert, &c.TLS.Key, &c.Page.Assets.Directory, &c.Page.Stylesheet.File}
	for _, piece := range c.Page.pieces() {
		files = append(files, piece.file)
	}
	for i := range c.Page.Favicon {
		files = append(files, &c.Page.Favicon[i].File)
	}
	for _, p := range files {
		if *p != "" && !filepath.IsAbs(*p) {
			*p = filepath.Join(filepath.Dir(path), *p)
		}
	}
	return c, nil
}

func Parse(data []byte) (*Config, error) {
	var c Config
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	// An empty file decodes as io.EOF, and is then a config of defaults,
	// which Complete() rejects for the keys that have none.
	if err := dec.Decode(&c); err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	if len(doc.Content) > 0 {
		c.written = doc.Content[0]
	}
	if err := c.Complete(); err != nil {
		return nil, err
	}
	return &c, nil
}

// Complete fills in defaults and checks everything that can be checked
// without LLDAP: values, and how the signup and cleanup settings fit
// together. Parse calls it; a config built or changed in code, as the
// live tests do, calls it again, and gets the same result each time.
func (c *Config) Complete() error {
	for _, complete := range []func() error{
		c.completeConnections,
		c.completePassword,
		c.completePage,
		c.completeHooks,
		c.completeLimits,
		c.completeSignup,
		c.completeCleanup,
	} {
		if err := complete(); err != nil {
			return err
		}
	}
	return nil
}

// completeConnections checks where the form listens, and how the service
// reaches LLDAP and knows its proxies.
func (c *Config) completeConnections() error {
	if c.Listen == "" {
		c.Listen = defaultListen
	}
	if err := checkURL("lldap.url", c.LLDAP.URL); err != nil {
		return err
	}
	c.LLDAP.URL = strings.TrimRight(c.LLDAP.URL, "/")
	if c.LLDAP.Username == "" {
		return errors.New("lldap.username is required: an LLDAP admin, since only admins can create users")
	}
	if c.LLDAP.PasswordFile == "" {
		return errors.New("lldap.password_file is required")
	}
	c.proxies = nil
	for _, p := range c.TrustedProxies {
		prefix, err := parsePrefix(p)
		if err != nil {
			return fmt.Errorf("trusted_proxies: '%s' is not an address or CIDR prefix", p)
		}
		c.proxies = append(c.proxies, prefix)
	}
	if _, _, err := net.SplitHostPort(c.Listen); err != nil {
		return fmt.Errorf("listen '%s' is not an address and port, such as 0.0.0.0:8080: %v", c.Listen, err)
	}
	return c.completeTLS()
}

// completeTLS checks the tls section: a certificate needs its key, and a
// setting that would serve HTTPS needs a certificate.
func (c *Config) completeTLS() error {
	t := &c.TLS
	if (t.Cert == "") != (t.Key == "") {
		return errors.New("tls.cert and tls.key go together: the certificate and its private key")
	}
	switch t.Serve {
	case "":
		t.Serve = ServeBoth
		if t.Cert == "" {
			t.Serve = ServeHTTP
		}
	case ServeBoth, ServeHTTPS:
		if t.Cert == "" {
			return fmt.Errorf("tls.serve is '%s', which serves HTTPS, but tls.cert and tls.key are not set", t.Serve)
		}
	case ServeHTTP:
	default:
		return fmt.Errorf("tls.serve is '%s'; use both, https or http", t.Serve)
	}
	if t.Listen == "" {
		return nil
	}
	if t.Serve == ServeHTTP {
		return errors.New("tls.listen is set, but tls.serve http serves no HTTPS")
	}
	if _, _, err := net.SplitHostPort(t.Listen); err != nil {
		return fmt.Errorf("tls.listen '%s' is not an address and port, such as 0.0.0.0:8443: %v", t.Listen, err)
	}
	if t.Listen == c.Listen {
		return errors.New("tls.listen is the same as listen; leave it out to serve HTTPS on listen")
	}
	return nil
}

// completeLimits fills in the limits' defaults and checks their values.
func (c *Config) completeLimits() error {
	if c.Limits.Window == 0 {
		c.Limits.Window = Duration(defaultWindow)
	}
	if c.Limits.PerAddress == 0 {
		c.Limits.PerAddress = defaultPerAddress
	}
	if c.Limits.Total == 0 {
		c.Limits.Total = defaultTotal
	}
	if c.Limits.PerAddress < 0 || c.Limits.Total < 0 {
		return errors.New("limits.per_address and limits.total must be positive")
	}
	return nil
}

// completeSignup checks what a new user gets: the time attribute's name,
// the groups and attributes, and the form's fields, each attribute from
// one source.
func (c *Config) completeSignup() error {
	timeAttr := c.Signup.TimeAttribute
	if c.Signup.RecordsTime() && !directory.AttributeNamePattern.MatchString(timeAttr) {
		return fmt.Errorf("signup.time_attribute '%s' %s, or %s for the date LLDAP itself records", timeAttr, directory.AttributeNameRule, CreationDate)
	}
	for _, g := range c.Signup.Groups {
		if strings.TrimSpace(g) == "" {
			return errors.New("signup.groups has an empty group name")
		}
	}
	for name := range c.Signup.Attributes {
		if timeAttr != "" && directory.SameName(name, timeAttr) {
			return fmt.Errorf("signup.attributes sets '%s', which is signup.time_attribute; the service sets it to the signup time", name)
		}
		if !directory.AttributeNamePattern.MatchString(name) {
			return fmt.Errorf("signup.attributes names '%s', which %s", name, directory.AttributeNameRule)
		}
	}

	fields, err := resolveFields(c.Signup.Form, c.Password.Method)
	if err != nil {
		return err
	}
	c.fields = fields
	// An attribute has one source: what a person types into a field, or
	// what the config gives every signup.
	for _, f := range c.fields {
		if f.Attribute == "" {
			continue
		}
		if timeAttr != "" && directory.SameName(f.Attribute, timeAttr) {
			return fmt.Errorf("signup.form has a field for attribute '%s', which is signup.time_attribute; the service sets it to the signup time", f.Attribute)
		}
		for name := range c.Signup.Attributes {
			if directory.SameName(f.Attribute, name) {
				return fmt.Errorf("signup.form has a field for attribute '%s', which signup.attributes also sets; give it one source", f.Attribute)
			}
		}
	}
	return nil
}

// completePassword checks the password step's settings, the Authelia
// section it may need, and the sign-in link. Every key must be used by the
// method chosen, so a setting that would do nothing is an error rather
// than a surprise.
func (c *Config) completePassword() error {
	p := &c.Password
	switch p.Method {
	case MethodAuthelia, MethodLLDAP, MethodCommand, MethodForm, MethodNone:
	case "":
		return errors.New("password.method is required: lldap, authelia, command, form or none, the way a new user gets a password")
	default:
		return fmt.Errorf("password.method is '%s'; use lldap, authelia, command, form or none", p.Method)
	}

	if p.Method == MethodForm {
		if err := checkLDAPURL(c.LLDAP.LDAPURL); err != nil {
			return err
		}
	} else if c.LLDAP.LDAPURL != "" {
		return fmt.Errorf("lldap.ldap_url is for password.method form, not '%s'", p.Method)
	}

	if p.Method == MethodCommand {
		if err := p.CommandConfig.complete("password"); err != nil {
			return err
		}
	} else if len(p.Argv) > 0 || p.Timeout != 0 {
		return fmt.Errorf("password.command and password.timeout are for password.method command, not '%s'", p.Method)
	}

	switch p.OnFailure {
	case "":
		p.OnFailure = OnFailureUndo
	case OnFailureUndo, OnFailureKeep:
		if p.Method == MethodNone {
			return errors.New("password.on_failure is set, but password.method none cannot fail")
		}
	default:
		return fmt.Errorf("password.on_failure is '%s'; use undo or keep", p.OnFailure)
	}

	if c.LoginURL != "" {
		if err := checkURL("login_url", c.LoginURL); err != nil {
			return err
		}
	}
	if p.Method != MethodAuthelia {
		// Without Authelia there is no default link, and the page shows
		// none unless login_url gives one.
		if c.Authelia.URL != "" {
			return fmt.Errorf("authelia.url is set, but password.method '%s' does not use Authelia; for the form's sign-in link, set login_url", p.Method)
		}
		return nil
	}

	// Authelia's address is where the service asks for a reset and, usually,
	// where people sign in, so either key fills in for the other. Both are
	// set only when the link goes somewhere else, such as a homepage in front
	// of Authelia.
	switch {
	case c.Authelia.URL == "" && c.LoginURL == "":
		return errors.New("password.method authelia needs Authelia's address: set authelia.url, or login_url if the form's sign-in link is Authelia's address")
	case c.Authelia.URL == "":
		c.Authelia.URL = withoutQuery(c.LoginURL)
	default:
		if err := checkURL("authelia.url", c.Authelia.URL); err != nil {
			return err
		}
	}
	c.Authelia.URL = strings.TrimRight(c.Authelia.URL, "/")
	if c.LoginURL == "" {
		c.LoginURL = c.Authelia.URL
	}
	return nil
}

// withoutQuery is u, a checked URL, without its query and fragment. A link
// to Authelia's sign-in page may carry where to send people afterwards, as
// ?rd=, which is no part of Authelia's own address.
func withoutQuery(u string) string {
	parsed, _ := url.Parse(u)
	parsed.RawQuery, parsed.ForceQuery = "", false
	parsed.Fragment, parsed.RawFragment = "", ""
	return parsed.String()
}

// completeHooks checks each hook that is set and fills in its defaults.
func (c *Config) completeHooks() error {
	hooks := []struct {
		key  string
		hook *HookConfig
		// onFailure is the default, or "" if the hook takes no on_failure.
		onFailure string
	}{
		{"hooks.signup.pre", c.Hooks.Signup.Pre, ""},
		{"hooks.signup.post", c.Hooks.Signup.Post, OnFailureKeep},
		{"hooks.cleanup.pre", c.Hooks.Cleanup.Pre, ""},
		{"hooks.cleanup.post", c.Hooks.Cleanup.Post, ""},
	}
	for _, h := range hooks {
		if h.hook == nil {
			continue
		}
		if err := h.hook.CommandConfig.complete(h.key); err != nil {
			return err
		}
		switch {
		case h.hook.OnFailure == "":
			h.hook.OnFailure = h.onFailure
		case h.onFailure == "":
			return fmt.Errorf("%s.on_failure is set, but only hooks.signup.post takes it; a pre hook's failure always stops what it comes before, and a cleanup post hook runs after the user is deleted", h.key)
		case h.hook.OnFailure != OnFailureUndo && h.hook.OnFailure != OnFailureKeep:
			return fmt.Errorf("%s.on_failure is '%s'; use undo or keep", h.key, h.hook.OnFailure)
		}
	}
	return nil
}

// Commands returns every program the config runs, by config key. The
// cleanup hooks are ignored with cleanup off, as the pending rule is.
func (c *Config) Commands() map[string]command.Command {
	out := map[string]command.Command{}
	if c.Password.Method == MethodCommand {
		out["password"] = c.Password.Command()
	}
	hooks := map[string]*HookConfig{"hooks.signup.pre": c.Hooks.Signup.Pre, "hooks.signup.post": c.Hooks.Signup.Post}
	if c.Cleanup.After.On() {
		hooks["hooks.cleanup.pre"] = c.Hooks.Cleanup.Pre
		hooks["hooks.cleanup.post"] = c.Hooks.Cleanup.Post
	}
	for key, h := range hooks {
		if h != nil {
			out[key] = h.Command()
		}
	}
	return out
}

// completeCleanup checks the cleanup section. With cleanup off, a pending
// rule may stay in the config and is ignored, so cleanup can be turned on
// and off with cleanup.after alone; only its syntax is checked, so a typo in
// it does not wait unnoticed for the day cleanup is turned on.
func (c *Config) completeCleanup() error {
	c.rule = pending.Rule{}
	rule, err := c.Cleanup.Pending.parse()
	if err != nil {
		return err
	}
	if !c.Cleanup.After.On() {
		return nil
	}
	if c.Signup.TimeAttribute == "" {
		return errors.New("cleanup.after is set but signup.time_attribute is not; cleanup counts a signup's age from it, so set it, such as signup.time_attribute: signup-time")
	}
	if len(rule.Conditions) == 0 {
		return errors.New("cleanup.after is set but cleanup.pending.if is empty; without a pending rule every signup older than cleanup.after would be deleted, approved or not")
	}

	// A rule that tests an attribute people fill in themselves would let a
	// person approve their own signup by what they type.
	for _, cond := range rule.Conditions {
		for _, f := range c.fields {
			if f.Attribute != "" && cond.Attribute() != "" && directory.SameName(f.Attribute, cond.Attribute()) {
				return fmt.Errorf("cleanup.pending.if condition '%s' tests attribute '%s', which signup.form lets people fill in, so they could approve themselves; test an attribute only admins set", cond.Text, f.Attribute)
			}
		}
	}

	// A signup that the rule does not count as pending could never be
	// cleaned up, which is a contradiction in the config, not a choice.
	if !rule.Match(c.newSignupShape()) {
		return fmt.Errorf("cleanup.pending.if does not match a user as a signup creates them (groups %v, attributes %v), so cleanup would never delete anyone", c.Signup.Groups, c.Signup.Attributes)
	}
	c.rule = rule
	return nil
}

// parse turns the section into a rule, checking only its syntax: the match
// value and the form of each condition. A missing section is an empty rule.
func (p *PendingConfig) parse() (pending.Rule, error) {
	var rule pending.Rule
	if p == nil {
		return rule, nil
	}
	switch p.Match {
	case "", "all":
		rule.Any = false
	case "any":
		rule.Any = true
	default:
		return rule, fmt.Errorf("cleanup.pending.match is '%s'; use 'all' or 'any'", p.Match)
	}
	for _, text := range p.If {
		cond, err := pending.ParseCondition(text)
		if err != nil {
			return rule, fmt.Errorf("cleanup.pending.if: %w", err)
		}
		rule.Conditions = append(rule.Conditions, cond)
	}
	return rule, nil
}

// newSignupShape is a user as a signup creates them, as far as the pending
// rule can see.
func (c *Config) newSignupShape() directory.User {
	u := directory.User{Attributes: directory.AttributeValues{}}
	u.Groups = append(u.Groups, c.Signup.Groups...)
	for name, value := range c.Signup.Attributes {
		u.Attributes.Set(name, value)
	}
	if c.Signup.TimeAttribute != "" {
		u.Attributes.Set(c.Signup.TimeAttribute, "set")
	}
	return u
}

// checkLDAPURL checks lldap.ldap_url, which password.method form needs.
func checkLDAPURL(s string) error {
	if s == "" {
		return errors.New("password.method form needs lldap.ldap_url, LLDAP's LDAP port, such as ldap://127.0.0.1:3890, or ldaps:// where the password crosses a network")
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "ldap" && u.Scheme != "ldaps") || u.Host == "" || (u.Path != "" && u.Path != "/") {
		return fmt.Errorf("lldap.ldap_url '%s' is not an ldap or ldaps URL with a host and no path, such as ldap://127.0.0.1:3890", s)
	}
	return nil
}

func checkURL(key, s string) error {
	if s == "" {
		return fmt.Errorf("%s is required", key)
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("%s '%s' is not an http or https URL", key, s)
	}
	return nil
}

func parsePrefix(s string) (netip.Prefix, error) {
	if strings.Contains(s, "/") {
		return netip.ParsePrefix(s)
	}
	addr, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Prefix{}, err
	}
	return netip.PrefixFrom(addr, addr.BitLen()), nil
}

// Duration is a positive Go duration such as "1h" or "30m".
type Duration time.Duration

func (d *Duration) UnmarshalYAML(n *yaml.Node) error {
	v, err := time.ParseDuration(n.Value)
	if err != nil || v <= 0 {
		return fmt.Errorf("line %d: '%s' is not a positive duration such as 1h or 30m", n.Line, n.Value)
	}
	*d = Duration(v)
	return nil
}

// Age is cleanup's age limit. Unset, 0 and -1 all mean never, so a config
// can say "never" explicitly; any other negative value is an error, because
// it could be read as never or as at once.
type Age time.Duration

func (a *Age) UnmarshalYAML(n *yaml.Node) error {
	switch n.Value {
	case "0", "-1":
		*a = 0
		return nil
	}
	v, err := time.ParseDuration(n.Value)
	if err != nil {
		return fmt.Errorf("line %d: cleanup.after '%s' is not a duration; use one such as 168h, or 0 or -1 to never expire", n.Line, n.Value)
	}
	if v < 0 {
		return fmt.Errorf("line %d: cleanup.after '%s' is negative; use a positive duration, or 0 or -1 to never expire", n.Line, n.Value)
	}
	*a = Age(v)
	return nil
}

func (a Age) On() bool { return a > 0 }
