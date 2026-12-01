// Package setup is the setup-lldap and check commands: creating in LLDAP the
// groups and attributes the config names, and reporting what LLDAP lacks.
package setup

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/MadReasonable/lldap-self-service/internal/config"
	"github.com/MadReasonable/lldap-self-service/internal/directory"
)

// Schema is the part of LLDAP that setup-lldap prepares and check reads;
// *lldap.Client implements it.
type Schema interface {
	Groups(ctx context.Context) (directory.GroupIDs, error)
	CreateGroup(ctx context.Context, name string) error
	UserAttributes(ctx context.Context) (directory.AttributeSchemas, error)
	AddUserAttribute(ctx context.Context, name, typ string) error
}

// Prepare creates what the config names that LLDAP lacks: the signup time
// attribute as a date and time, unless it is LLDAP's own creation_date; each
// signup attribute as text; and each signup group. A config that names none
// of them needs nothing created. It leaves anything that exists as it is,
// so it is safe to run again, and reports each thing it creates through
// created.
//
// Groups and attributes that only the pending rule names are not created:
// a rule that names one that does not exist is far more likely a typo than
// a new group, and 'not-in-group' with a typo would match every signup.
func Prepare(ctx context.Context, cfg *config.Config, s Schema, created func(string)) error {
	attrs, err := s.UserAttributes(ctx)
	if err != nil {
		return err
	}
	if timeAttr := cfg.Signup.TimeAttribute; cfg.Signup.RecordsTime() {
		if _, ok := attrs.Get(timeAttr); !ok {
			if err := s.AddUserAttribute(ctx, timeAttr, "DATE_TIME"); err != nil {
				return fmt.Errorf("creating user attribute '%s': %w", timeAttr, err)
			}
			created(fmt.Sprintf("user attribute '%s', a date and time", timeAttr))
		}
	}
	for _, name := range cfg.TextAttributes() {
		if _, ok := attrs.Get(name); ok {
			continue
		}
		if err := s.AddUserAttribute(ctx, name, "STRING"); err != nil {
			return fmt.Errorf("creating user attribute '%s': %w", name, err)
		}
		attrs.Add(directory.AttributeSchema{Name: name, Type: "STRING"})
		created(fmt.Sprintf("user attribute '%s', text", name))
	}

	groups, err := s.Groups(ctx)
	if err != nil {
		return err
	}
	for _, name := range cfg.Signup.Groups {
		if _, ok := groups.ID(name); ok {
			continue
		}
		if err := s.CreateGroup(ctx, name); err != nil {
			return fmt.Errorf("creating group '%s': %w", name, err)
		}
		groups.Add(name, 0) // so a name listed twice is created once
		created(fmt.Sprintf("group '%s'", name))
	}
	return Check(ctx, cfg, s)
}

// Check reports everything the config names that LLDAP lacks, or has in a
// form the service cannot use, in one error.
func Check(ctx context.Context, cfg *config.Config, s Schema) error {
	attrs, err := s.UserAttributes(ctx)
	if err != nil {
		return err
	}
	groups, err := s.Groups(ctx)
	if err != nil {
		return err
	}
	var problems []string

	if timeAttr := cfg.Signup.TimeAttribute; timeAttr != "" {
		switch a, ok := attrs.Get(timeAttr); {
		case !ok:
			problems = append(problems, fmt.Sprintf("user attribute '%s' in signup.time_attribute does not exist; run setup-lldap to create it", timeAttr))
		case a.Type != "DATE_TIME":
			problems = append(problems, fmt.Sprintf("user attribute '%s' is %s; signup.time_attribute must be a date and time (DATE_TIME)", timeAttr, a.Type))
		}
	}
	for _, name := range cfg.TextAttributes() {
		if _, ok := attrs.Get(name); !ok {
			problems = append(problems, fmt.Sprintf("user attribute '%s', which a signup sets, does not exist; run setup-lldap to create it", name))
		}
	}
	for _, name := range cfg.Signup.Groups {
		if _, ok := groups.ID(name); !ok {
			problems = append(problems, fmt.Sprintf("group '%s' in signup.groups does not exist; run setup-lldap to create it", name))
		}
	}
	for _, c := range cfg.Rule().Conditions {
		if g := c.Group(); g != "" {
			if _, ok := groups.ID(g); !ok {
				problems = append(problems, fmt.Sprintf("group '%s' in cleanup.pending.if condition '%s' does not exist; create it in LLDAP or correct the name", g, c.Text))
			}
		}
		if a := c.Attribute(); a != "" {
			if _, ok := attrs.Get(a); !ok {
				problems = append(problems, fmt.Sprintf("user attribute '%s' in cleanup.pending.if condition '%s' does not exist; create it in LLDAP or correct the name", a, c.Text))
			}
		}
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "\n"))
	}
	return nil
}
