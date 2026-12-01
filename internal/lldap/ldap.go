package lldap

import (
	"context"
	"fmt"
	"net"
	"time"

	"github.com/go-ldap/ldap/v3"
)

// LDAP sets passwords through LLDAP's LDAP port, for password.method form.
// LLDAP's web API takes a new password only as the messages of OPAQUE, a
// protocol the browser or LLDAP's own tools run; its LDAP port takes the
// standard Password Modify operation, with the password in plain form, and
// runs OPAQUE itself (LLDAP 0.6.3, from source). An ldap:// URL therefore
// sends the password unencrypted, and ldaps:// is for a password that
// crosses a network.
//
// Each call opens a connection of its own, signs in, and closes it: a
// password is set once per signup, so a connection kept open would be idle
// almost all the time.
type LDAP struct {
	url      string
	username string
	password string
}

// LDAP is a client for LLDAP's LDAP port at url, signed in as the same
// admin c signs in as.
func (c *Client) LDAP(url string) *LDAP {
	return &LDAP{url: url, username: c.username, password: c.password}
}

// ldapTimeout bounds each connection, so an LDAP port that accepts and
// never answers cannot hold a signup.
const ldapTimeout = 30 * time.Second

// connect opens a connection, reads LLDAP's base DN, and signs in; the
// connection closes when ctx ends, or when the caller calls done. LLDAP
// names every user uid=ID,ou=people,BASE, where BASE is its ldap_base_dn
// setting, and answers the root DSE, which gives BASE, before a sign-in
// (LLDAP 0.6.3, from source); so the config needs no base DN of its own.
func (l *LDAP) connect(ctx context.Context) (conn *ldap.Conn, base string, done func(), err error) {
	conn, err = ldap.DialURL(l.url, ldap.DialWithDialer(&net.Dialer{Timeout: ldapTimeout}))
	if err != nil {
		return nil, "", nil, fmt.Errorf("connecting to LLDAP's LDAP port at '%s': %w", l.url, err)
	}
	conn.SetTimeout(ldapTimeout)
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	done = func() {
		stop()
		conn.Close()
	}
	fail := func(err error) (*ldap.Conn, string, func(), error) {
		done()
		return nil, "", nil, err
	}

	dse, err := conn.Search(ldap.NewSearchRequest("", ldap.ScopeBaseObject, ldap.NeverDerefAliases, 1, 0, false,
		"(objectClass=*)", []string{"namingContexts"}, nil))
	if err != nil {
		return fail(fmt.Errorf("reading the base DN from LLDAP's LDAP port at '%s': %w", l.url, err))
	}
	if len(dse.Entries) != 1 || dse.Entries[0].GetAttributeValue("namingContexts") == "" {
		return fail(fmt.Errorf("LLDAP's LDAP port at '%s' gave no base DN; is it LLDAP?", l.url))
	}
	base = dse.Entries[0].GetAttributeValue("namingContexts")

	if err := conn.Bind(userDN(l.username, base), l.password); err != nil {
		return fail(fmt.Errorf("signing in to LLDAP's LDAP port at '%s' as '%s': %w", l.url, l.username, err))
	}
	return conn, base, done, nil
}

func userDN(id, base string) string {
	return "uid=" + ldap.EscapeDN(id) + ",ou=people," + base
}

// SetPassword sets the password of the user id, which LLDAP lets an admin
// do for any user (LLDAP 0.6.3, from source).
func (l *LDAP) SetPassword(ctx context.Context, id, password string) error {
	conn, base, done, err := l.connect(ctx)
	if err != nil {
		return err
	}
	defer done()
	if _, err := conn.PasswordModify(ldap.NewPasswordModifyRequest(userDN(id, base), "", password)); err != nil {
		return fmt.Errorf("setting the password of '%s' through LLDAP's LDAP port: %w", id, err)
	}
	return nil
}

// Check signs in to the LDAP port, for check and serve's startup warnings.
func (l *LDAP) Check(ctx context.Context) error {
	_, _, done, err := l.connect(ctx)
	if err != nil {
		return err
	}
	done()
	return nil
}
