// Package pending is the rule that decides whether a user still counts as a
// pending signup, which cleanup deletes once it is old enough: conditions on
// groups and attributes, combined with all or any.
package pending

import (
	"fmt"
	"strings"

	"github.com/MadReasonable/lldap-self-service/internal/directory"
)

func hasValue(u directory.User, attr, value string) bool {
	for _, v := range u.Attributes.Get(attr) {
		if v == value {
			return true
		}
	}
	return false
}

// Rule decides whether a user still counts as pending: all of its conditions
// must be true, or with Any, at least one.
type Rule struct {
	Any        bool
	Conditions []Condition
}

func (r Rule) Match(u directory.User) bool {
	for _, c := range r.Conditions {
		if c.Match(u) == r.Any {
			return r.Any
		}
	}
	return !r.Any
}

type conditionKind int

const (
	inGroup conditionKind = iota
	notInGroup
	noGroups
	has
	lacks
)

// Condition is one entry of cleanup.pending.if, such as 'in-group:pending'
// or 'lacks:approved=yes'.
type Condition struct {
	Text     string
	kind     conditionKind
	name     string // group or attribute name
	value    string
	hasValue bool
}

func ParseCondition(text string) (Condition, error) {
	c := Condition{Text: text}
	if text == "no-groups" {
		c.kind = noGroups
		return c, nil
	}
	op, arg, ok := strings.Cut(text, ":")
	if !ok || arg == "" {
		return c, fmt.Errorf("'%s' is not a condition; use in-group:NAME, not-in-group:NAME, no-groups, has:ATTR, lacks:ATTR, has:ATTR=VALUE or lacks:ATTR=VALUE", text)
	}
	switch op {
	case "in-group", "not-in-group":
		c.kind = inGroup
		if op == "not-in-group" {
			c.kind = notInGroup
		}
		c.name = arg
	case "has", "lacks":
		c.kind = has
		if op == "lacks" {
			c.kind = lacks
		}
		c.name, c.value, c.hasValue = strings.Cut(arg, "=")
		if c.name == "" {
			return c, fmt.Errorf("'%s' names no attribute", text)
		}
	default:
		return c, fmt.Errorf("'%s' has an unknown condition '%s'; use in-group, not-in-group, no-groups, has or lacks", text, op)
	}
	return c, nil
}

func (c Condition) Match(u directory.User) bool {
	switch c.kind {
	case inGroup:
		return u.InGroup(c.name)
	case notInGroup:
		return !u.InGroup(c.name)
	case noGroups:
		return len(u.Groups) == 0
	case has, lacks:
		var present bool
		if c.hasValue {
			present = hasValue(u, c.name, c.value)
		} else {
			present = len(u.Attributes.Get(c.name)) > 0
		}
		return present == (c.kind == has)
	}
	return false
}

// Group is the group a condition names, or "" if it names none.
func (c Condition) Group() string {
	if c.kind == inGroup || c.kind == notInGroup {
		return c.name
	}
	return ""
}

// Attribute is the attribute a condition names, or "" if it names none.
func (c Condition) Attribute() string {
	if c.kind == has || c.kind == lacks {
		return c.name
	}
	return ""
}
