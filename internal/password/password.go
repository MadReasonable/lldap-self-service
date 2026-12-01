// Package password runs the password step, what a signup does once the
// user exists in LLDAP, with no password: it gives the person a way to set
// one. password.method chooses it:
//
//   - authelia asks Authelia to email its password reset link, as its own
//     "Reset password?" page does;
//   - lldap asks LLDAP to email the link to its own reset page;
//   - command runs a program of the installer's own, which does whatever the
//     installation needs, such as sending mail of its own;
//   - form sets the password the person typed on the form, through LLDAP's
//     LDAP port;
//   - none does nothing, and leaves the account for an admin to give a
//     password.
//
// The two email based methods, authelia and lldap, also show that the
// person owns the address, since only they can follow the link; a command
// shows it only if it does the same, and form and none never do.
package password

import (
	"context"

	"github.com/MadReasonable/lldap-self-service/internal/authelia"
	"github.com/MadReasonable/lldap-self-service/internal/command"
	"github.com/MadReasonable/lldap-self-service/internal/config"
	"github.com/MadReasonable/lldap-self-service/internal/lldap"
)

// Step runs the password step for a new user.
type Step interface {
	// Start runs the step for the user in in. The message, if not empty, is
	// for the person signing up, and replaces the page's own text for the
	// outcome.
	Start(ctx context.Context, in command.Input) (message string, err error)
	// Healthy checks what the step needs without running it, for check and
	// serve's startup warnings.
	Healthy(ctx context.Context) error
}

// New returns the step cfg's password.method names.
func New(cfg *config.Config, l *lldap.Client, a *authelia.Client) Step {
	switch cfg.Password.Method {
	case config.MethodAuthelia:
		return autheliaStep{a}
	case config.MethodLLDAP:
		return lldapStep{l}
	case config.MethodCommand:
		return commandStep{cfg.Password.Command()}
	case config.MethodForm:
		return formStep{l.LDAP(cfg.LLDAP.LDAPURL)}
	default:
		return noneStep{}
	}
}

type autheliaStep struct{ a *authelia.Client }

func (s autheliaStep) Start(ctx context.Context, in command.Input) (string, error) {
	return "", s.a.StartReset(ctx, in.User.ID)
}

func (s autheliaStep) Healthy(ctx context.Context) error { return s.a.Healthy(ctx) }

type lldapStep struct{ l *lldap.Client }

func (s lldapStep) Start(ctx context.Context, in command.Input) (string, error) {
	return "", s.l.StartReset(ctx, in.User.ID)
}

func (s lldapStep) Healthy(ctx context.Context) error { return s.l.ResetEnabled(ctx) }

type commandStep struct{ c command.Command }

func (s commandStep) Start(ctx context.Context, in command.Input) (string, error) {
	return s.c.Run(ctx, in)
}

func (s commandStep) Healthy(context.Context) error { return s.c.Found("password") }

// passwordSetter sets a user's password; *lldap.LDAP implements it, and
// tests replace it.
type passwordSetter interface {
	SetPassword(ctx context.Context, id, password string) error
	Check(ctx context.Context) error
}

type formStep struct{ ldap passwordSetter }

func (s formStep) Start(ctx context.Context, in command.Input) (string, error) {
	return "", s.ldap.SetPassword(ctx, in.User.ID, in.Password)
}

func (s formStep) Healthy(ctx context.Context) error { return s.ldap.Check(ctx) }

type noneStep struct{}

func (noneStep) Start(context.Context, command.Input) (string, error) { return "", nil }
func (noneStep) Healthy(context.Context) error                        { return nil }
