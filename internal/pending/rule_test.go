package pending

import (
	"testing"

	"github.com/MadReasonable/lldap-self-service/internal/directory"
)

func TestConditions(t *testing.T) {
	alice := directory.User{
		ID:         "alice",
		Groups:     []string{"pending"},
		Attributes: map[string][]string{"approved": {"no"}, "signup-time": {"2026-12-01T00:00:00Z"}},
	}
	bare := directory.User{ID: "bob", Attributes: map[string][]string{}}

	for _, tc := range []struct {
		cond  string
		user  directory.User
		match bool
	}{
		{"in-group:pending", alice, true},
		{"in-group:Pending", alice, true}, // group names compare as LLDAP does, ignoring case
		{"in-group:household", alice, false},
		{"not-in-group:household", alice, true},
		{"not-in-group:pending", alice, false},
		{"not-in-group:PENDING", alice, false},
		{"no-groups", alice, false},
		{"no-groups", bare, true},
		{"has:approved", alice, true},
		{"has:Approved", alice, true},
		{"has:approved", bare, false},
		{"lacks:approved", bare, true},
		{"has:approved=no", alice, true},
		{"has:approved=yes", alice, false},
		{"lacks:approved=yes", alice, true},
		{"lacks:approved=yes", bare, true},
		{"lacks:approved=no", alice, false},
	} {
		c, err := ParseCondition(tc.cond)
		if err != nil {
			t.Fatalf("%s: %v", tc.cond, err)
		}
		if got := c.Match(tc.user); got != tc.match {
			t.Errorf("%s on %s = %v, want %v", tc.cond, tc.user.ID, got, tc.match)
		}
	}
}

func TestBadConditions(t *testing.T) {
	for _, s := range []string{"", "pending", "in-group:", "has:", "has:=x", "member:x", "no-groups:x"} {
		if _, err := ParseCondition(s); err == nil {
			t.Errorf("'%s' parsed, want an error", s)
		}
	}
}

func TestRuleCombining(t *testing.T) {
	inPending, _ := ParseCondition("in-group:pending")
	notHousehold, _ := ParseCondition("not-in-group:household")
	both := directory.User{Groups: []string{"pending", "household"}}
	neither := directory.User{Groups: []string{"other"}}
	onlyPending := directory.User{Groups: []string{"pending"}}

	all := Rule{Conditions: []Condition{inPending, notHousehold}}
	anyRule := Rule{Any: true, Conditions: []Condition{inPending, notHousehold}}

	for _, tc := range []struct {
		name string
		rule Rule
		user directory.User
		want bool
	}{
		{"all, both true", all, onlyPending, true},
		{"all, one false", all, both, false},
		{"any, one true", anyRule, both, true},
		{"any, one true (not in household)", anyRule, neither, true},
		{"any, none true", anyRule, directory.User{Groups: []string{"household"}}, false},
	} {
		if got := tc.rule.Match(tc.user); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}
