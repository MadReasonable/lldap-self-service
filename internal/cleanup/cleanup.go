// Package cleanup deletes signups that were never approved.
package cleanup

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/MadReasonable/lldap-self-service/internal/command"
	"github.com/MadReasonable/lldap-self-service/internal/config"
	"github.com/MadReasonable/lldap-self-service/internal/directory"
	"github.com/MadReasonable/lldap-self-service/internal/pending"
	"github.com/MadReasonable/lldap-self-service/internal/setup"
)

// Directory is the part of LLDAP cleanup uses; *lldap.Client implements
// it, and tests replace it.
type Directory interface {
	Users(ctx context.Context) ([]directory.User, error)
	DeleteUser(ctx context.Context, id string) error
}

// Cleanup deletes signups that were never approved. It deletes a user only
// if all three hold: the user has a time in the attribute
// signup.time_attribute names; that time is older than cleanup.after; and
// the user matches the pending rule, which approving someone in LLDAP makes
// false. The config requires signup.time_attribute with cleanup on.
//
// With an attribute of the installer's own, only this service sets the
// time, so accounts made by hand, and signups from before the attribute was
// named, are never touched. With LLDAP's creation_date, every user has a
// time, and the pending rule alone decides.
//
// Whatever the rule says, a member of one of LLDAP's own groups is never
// deleted: those are the accounts that run the directory.
//
// For each user due for deletion, the pre hook runs first, and a failure
// spares the user until the next run; the post hook runs once the user is
// deleted, so a failure there is only logged.
//
// Each run first checks that LLDAP has every group and attribute the config
// names, as check does, and deletes nothing if it does not: serve starts
// whether or not LLDAP matches the config, and a rule naming a group LLDAP
// lacks, such as 'not-in-group' with a typo, would match every signup.
type Cleanup struct {
	dir      Directory
	verify   func(context.Context) error
	rule     pending.Rule
	timeAttr string
	after    time.Duration
	hooks    config.HookPair
	log      *slog.Logger
	now      func() time.Time
}

// protectedGroups are the groups LLDAP creates for itself (LLDAP 0.6.3):
// its admins, and the accounts that may set passwords or read the directory,
// such as the one Authelia signs in with.
var protectedGroups = []string{"lldap_admin", "lldap_password_manager", "lldap_strict_readonly"}

func inProtectedGroup(u directory.User) bool {
	for _, g := range protectedGroups {
		if u.InGroup(g) {
			return true
		}
	}
	return false
}

func New(cfg *config.Config, dir Directory, schema setup.Schema, log *slog.Logger) *Cleanup {
	return &Cleanup{
		dir:      dir,
		verify:   func(ctx context.Context) error { return setup.Check(ctx, cfg, schema) },
		rule:     cfg.Rule(),
		timeAttr: cfg.Signup.TimeAttribute,
		after:    time.Duration(cfg.Cleanup.After),
		hooks:    cfg.Hooks.Cleanup,
		log:      log,
		now:      time.Now,
	}
}

// Run cleans up at once and then at an interval of an hour, or of
// cleanup.after if that is shorter, until ctx ends.
func (c *Cleanup) Run(ctx context.Context) {
	interval := min(time.Hour, c.after)
	for {
		if err := c.Once(ctx); err != nil && ctx.Err() == nil {
			c.log.Error("cleanup", "outcome", "skipped", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(interval):
		}
	}
}

// Once deletes every user that is due for deletion, and goes on past a user
// it fails to delete, so one failure does not hold up the rest.
func (c *Cleanup) Once(ctx context.Context) error {
	if err := c.verify(ctx); err != nil {
		return fmt.Errorf("LLDAP does not match the config, so nothing was deleted: %w", err)
	}
	users, err := c.dir.Users(ctx)
	if err != nil {
		return err
	}
	cutoff := c.now().Add(-c.after)
	for _, u := range users {
		values := u.Attributes.Get(c.timeAttr)
		if len(values) == 0 {
			continue
		}
		signedUp, err := time.Parse(time.RFC3339, values[0])
		if err != nil {
			c.log.Warn("cleanup", "user", u.ID, "outcome", "skipped", "reason", "the signup time is not a date and time", "value", values[0])
			continue
		}
		if !signedUp.Before(cutoff) || !c.rule.Match(u) || inProtectedGroup(u) {
			continue
		}
		in := command.Input{User: command.NewInputUser(u)}
		if pre := c.hooks.Pre; pre != nil {
			in.Event = "cleanup.pre"
			if _, err := pre.Command().Run(ctx, in); err != nil {
				c.log.Warn("cleanup", "user", u.ID, "outcome", "spared", "err", err)
				continue
			}
		}
		if err := c.dir.DeleteUser(ctx, u.ID); err != nil {
			c.log.Error("cleanup", "user", u.ID, "outcome", "failed", "err", err)
			continue
		}
		log := c.log.With("user", u.ID, "email", u.Email, "outcome", "deleted", "signed_up", signedUp.Format(time.RFC3339))
		if post := c.hooks.Post; post != nil {
			in.Event = "cleanup.post"
			if _, err := post.Command().Run(ctx, in); err != nil {
				log.Error("cleanup", "err", err)
				continue
			}
		}
		log.Info("cleanup")
	}
	return nil
}
