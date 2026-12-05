package config

import (
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

// Show writes the config as the service uses it, for show-config: every
// setting that has a value, whether the file gives it, a default fills it
// in or another key does, with a comment on each value the file does not
// give saying where it came from, and on each setting the service ignores.
// The output is itself a config that loads to the same settings, so it can
// be compared with an earlier one or saved as the config. It holds no
// secrets, since the config holds none: the LLDAP password is in the file
// lldap.password_file names.
func (c *Config) Show(w io.Writer) error {
	enc := yaml.NewEncoder(w)
	enc.SetIndent(2)
	if err := enc.Encode(c.shown()); err != nil {
		return err
	}
	return enc.Close()
}

// Comments on values the file does not give.
const (
	isDefault     = "default"
	cleanupIsOff  = "cleanup is off"
	ignoredNoClup = "ignored: cleanup is off"
)

func (c *Config) shown() *yaml.Node {
	root := mapping()
	c.put(root, "listen", text(c.Listen), c.from(isDefault, "listen"))

	tlsBlock := mapping()
	if c.TLS.Cert != "" {
		c.put(tlsBlock, "cert", text(c.TLS.Cert), "")
		c.put(tlsBlock, "key", text(c.TLS.Key), "")
	}
	serveComment := c.from(isDefault, "tls", "serve")
	if serveComment != "" && c.TLS.Cert == "" {
		serveComment = "default without tls.cert"
	}
	c.put(tlsBlock, "serve", text(c.TLS.Serve), serveComment)
	if c.TLS.Listen != "" {
		c.put(tlsBlock, "listen", text(c.TLS.Listen), "")
	}
	c.put(root, "tls", tlsBlock, "")
	if len(c.TrustedProxies) > 0 {
		c.put(root, "trusted_proxies", list(c.TrustedProxies), "")
	}
	c.put(root, "page", c.shownPage(), "")

	lldap := mapping()
	c.put(lldap, "url", text(c.LLDAP.URL), "")
	c.put(lldap, "username", text(c.LLDAP.Username), "")
	c.put(lldap, "password_file", text(c.LLDAP.PasswordFile), "")
	if c.LLDAP.LDAPURL != "" {
		c.put(lldap, "ldap_url", text(c.LLDAP.LDAPURL), "")
	}
	c.put(root, "lldap", lldap, "")

	p := c.Password
	password := mapping()
	c.put(password, "method", text(p.Method), "")
	if p.Method == MethodCommand {
		c.put(password, "command", list(p.Argv), "")
		c.put(password, "timeout", text(short(time.Duration(p.Timeout))), c.from(isDefault, "password", "timeout"))
	}
	if p.Method != MethodNone {
		c.put(password, "on_failure", text(p.OnFailure), c.from(isDefault, "password", "on_failure"))
	}
	c.put(root, "password", password, "")

	if p.Method == MethodAuthelia {
		authelia := mapping()
		c.put(authelia, "url", text(c.Authelia.URL), c.from("from login_url, without its query", "authelia", "url"))
		c.put(root, "authelia", authelia, "")
	}
	if c.LoginURL != "" {
		c.put(root, "login_url", text(c.LoginURL), c.from("from authelia.url", "login_url"))
	}

	limits := mapping()
	c.put(limits, "window", text(short(time.Duration(c.Limits.Window))), c.from(isDefault, "limits", "window"))
	c.put(limits, "per_address", number(c.Limits.PerAddress), c.from(isDefault, "limits", "per_address"))
	c.put(limits, "total", number(c.Limits.Total), c.from(isDefault, "limits", "total"))
	c.put(root, "limits", limits, "")

	c.put(root, "signup", c.shownSignup(), "")
	c.put(root, "cleanup", c.shownCleanup(), "")
	if hooks := c.shownHooks(); len(hooks.Content) > 0 {
		c.put(root, "hooks", hooks, "")
	}
	return root
}

// shownPage prints the assets directory, if the config names one, the
// lists of sources, the stylesheet, if the config names one, and the
// icons, if it lists any, then each page's browser_title
// and each of its pieces that has text or a file; a piece left to the
// page has neither.
func (c *Config) shownPage() *yaml.Node {
	pages := map[string]*yaml.Node{}
	page := mapping()
	if a := c.Page.Assets; a.Directory != "" {
		assets := mapping()
		c.put(assets, "directory", text(a.Directory), "")
		c.put(assets, "url_path", text(a.URLPath), c.from(isDefault, "page", "assets", "url_path"))
		c.put(page, "assets", assets, "")
	}
	sources := mapping()
	for _, l := range []struct {
		name string
		list []string
	}{
		{"images", c.Page.Sources.Images},
		{"fonts", c.Page.Sources.Fonts},
		{"stylesheets", c.Page.Sources.Stylesheets},
	} {
		c.put(sources, l.name, list(l.list), c.from(isDefault, "page", "sources", l.name))
	}
	c.put(page, "sources", sources, "")
	if s := c.Page.Stylesheet; s.File != "" {
		stylesheet := mapping()
		c.put(stylesheet, "file", text(s.File), "")
		c.put(stylesheet, "mode", text(s.Mode), c.from(isDefault, "page", "stylesheet", "mode"))
		c.put(page, "stylesheet", stylesheet, "")
	}
	if len(c.Page.Favicon) > 0 {
		icons := &yaml.Node{Kind: yaml.SequenceNode}
		for _, f := range c.Page.Favicon {
			icon := mapping()
			c.put(icon, "file", text(f.File), "")
			if len(f.Sizes) > 0 {
				c.put(icon, "sizes", list(f.Sizes), "")
			}
			icons.Content = append(icons.Content, icon)
		}
		c.put(page, "favicon", icons, "")
	}
	for _, p := range []struct{ key, browserTitle, title string }{
		{PageSignup, c.Page.Signup.BrowserTitle, c.Page.Signup.Title},
		{PageConfirmation, c.Page.Confirmation.BrowserTitle, c.Page.Confirmation.Title},
	} {
		name := strings.TrimPrefix(p.key, "page.")
		comment := isDefault
		if p.browserTitle == p.title {
			comment = "from " + p.key + "." + PieceTitle
		}
		pages[p.key] = mapping()
		c.put(pages[p.key], "browser_title", text(p.browserTitle), c.from(comment, "page", name, "browser_title"))
		c.put(page, name, pages[p.key], "")
	}
	for _, ref := range c.Page.pieces() {
		at := strings.LastIndex(ref.key, ".")
		pageKey, name := ref.key[:at], ref.key[at+1:]
		path := []any{"page", strings.TrimPrefix(pageKey, "page."), name}
		switch {
		case *ref.file != "":
			c.put(pages[pageKey], name+"_file", text(*ref.file), "")
		case *ref.text != "":
			c.put(pages[pageKey], name, text(*ref.text), c.from(isDefault, path...))
		}
	}
	return page
}

func (c *Config) shownSignup() *yaml.Node {
	s := c.Signup
	signup := mapping()
	if s.TimeAttribute != "" {
		c.put(signup, "time_attribute", text(s.TimeAttribute), "")
	}
	if len(s.Groups) > 0 {
		c.put(signup, "groups", list(s.Groups), "")
	}
	if len(s.Attributes) > 0 {
		attributes := mapping()
		names := make([]string, 0, len(s.Attributes))
		for name := range s.Attributes {
			names = append(names, name)
		}
		slices.Sort(names)
		for _, name := range names {
			c.put(attributes, name, text(s.Attributes[name]), "")
		}
		c.put(signup, "attributes", attributes, "")
	}

	// The default form is marked once, on the list; a form the file gives
	// is marked on each label, hint or required it leaves to its default.
	given := c.has("signup", "form")
	form := &yaml.Node{Kind: yaml.SequenceNode}
	for i, f := range c.fields {
		entry := mapping()
		name := f.Builtin
		if name == "" {
			name = f.Attribute
		}
		mark := func(key string) string {
			if !given {
				return ""
			}
			return c.from(isDefault, "signup", "form", i, key)
		}
		c.put(entry, "field", text(name), "")
		c.put(entry, "label", text(f.Label), mark("label"))
		c.put(entry, "hint", text(f.Hint), mark("hint"))
		c.put(entry, "required", boolean(f.Required), mark("required"))
		form.Content = append(form.Content, entry)
	}
	formComment := ""
	if !given {
		formComment = "default form"
	}
	c.put(signup, "form", form, formComment)
	return signup
}

func (c *Config) shownCleanup() *yaml.Node {
	cleanup := mapping()
	if !c.Cleanup.After.On() {
		c.put(cleanup, "after", number(0), cleanupIsOff)
	} else {
		c.put(cleanup, "after", text(short(time.Duration(c.Cleanup.After))), "")
	}
	if pr := c.Cleanup.Pending; pr != nil {
		pending := mapping()
		match := pr.Match
		if match == "" {
			match = "all"
		}
		c.put(pending, "match", text(match), c.from(isDefault, "cleanup", "pending", "match"))
		c.put(pending, "if", list(pr.If), "")
		comment := ""
		if !c.Cleanup.After.On() {
			comment = ignoredNoClup
		}
		c.put(cleanup, "pending", pending, comment)
	}
	return cleanup
}

func (c *Config) shownHooks() *yaml.Node {
	hooks := mapping()
	for _, group := range []struct {
		name string
		pair HookPair
	}{{"signup", c.Hooks.Signup}, {"cleanup", c.Hooks.Cleanup}} {
		pair := mapping()
		for _, h := range []struct {
			name string
			hook *HookConfig
		}{{"pre", group.pair.Pre}, {"post", group.pair.Post}} {
			if h.hook == nil {
				continue
			}
			hook := mapping()
			c.put(hook, "command", list(h.hook.Argv), "")
			c.put(hook, "timeout", text(short(time.Duration(h.hook.Timeout))), c.from(isDefault, "hooks", group.name, h.name, "timeout"))
			if h.hook.OnFailure != "" {
				c.put(hook, "on_failure", text(h.hook.OnFailure), c.from(isDefault, "hooks", group.name, h.name, "on_failure"))
			}
			c.put(pair, h.name, hook, "")
		}
		if len(pair.Content) == 0 {
			continue
		}
		comment := ""
		if group.name == "cleanup" && !c.Cleanup.After.On() {
			comment = ignoredNoClup
		}
		c.put(hooks, group.name, pair, comment)
	}
	return hooks
}

// from is comment if the file does not give the setting at path, and ""
// if it does.
func (c *Config) from(comment string, path ...any) string {
	if c.has(path...) {
		return ""
	}
	return comment
}

// has reports whether the file gives the setting at path: mapping keys as
// strings, list entries as ints.
func (c *Config) has(path ...any) bool {
	n := c.written
	for _, step := range path {
		if n == nil {
			return false
		}
		switch s := step.(type) {
		case string:
			if n.Kind != yaml.MappingNode {
				return false
			}
			var next *yaml.Node
			for i := 0; i+1 < len(n.Content); i += 2 {
				if n.Content[i].Value == s {
					next = n.Content[i+1]
				}
			}
			n = next
		case int:
			if n.Kind != yaml.SequenceNode || s >= len(n.Content) {
				return false
			}
			n = n.Content[s]
		}
	}
	return n != nil
}

// put adds key: value to m, with comment after the key if value is a block
// of its own, and after the value otherwise.
func (c *Config) put(m *yaml.Node, key string, value *yaml.Node, comment string) {
	k := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}
	if comment != "" {
		comment = "# " + comment
		if value.Kind == yaml.MappingNode || (value.Kind == yaml.SequenceNode && value.Style != yaml.FlowStyle) {
			k.LineComment = comment
		} else {
			value.LineComment = comment
		}
	}
	m.Content = append(m.Content, k, value)
}

func mapping() *yaml.Node { return &yaml.Node{Kind: yaml.MappingNode} }

func text(s string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: s} }

func number(n int) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: strconv.Itoa(n)}
}

func boolean(b bool) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: strconv.FormatBool(b)}
}

func list(items []string) *yaml.Node {
	l := &yaml.Node{Kind: yaml.SequenceNode, Style: yaml.FlowStyle}
	for _, s := range items {
		l.Content = append(l.Content, text(s))
	}
	return l
}

// short writes d as a config would, without zero units: 1h, not 1h0m0s.
func short(d time.Duration) string {
	s := d.String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}
