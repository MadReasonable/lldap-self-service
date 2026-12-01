package setup

import (
	"context"
	"strings"
	"testing"

	"github.com/MadReasonable/lldap-self-service/internal/directory"
	"github.com/MadReasonable/lldap-self-service/internal/testkit"
)

// A config that names no signup time, groups or attributes needs nothing in
// LLDAP beyond its built-in attributes: setup-lldap creates nothing, and check
// passes on an LLDAP nobody has prepared.
func TestDefaultConfigNeedsNothingInLLDAP(t *testing.T) {
	cfg := testkit.Config(t, "")
	dir := testkit.NewDirectory()
	var created []string
	if err := Prepare(context.Background(), cfg, dir, func(s string) { created = append(created, s) }); err != nil {
		t.Fatal(err)
	}
	if len(created) != 0 || len(dir.AddedAttrs) != 0 || len(dir.CreatedGroups) != 0 {
		t.Errorf("setup-lldap created %v, want nothing", created)
	}
	if err := Check(context.Background(), cfg, dir); err != nil {
		t.Errorf("check: %v", err)
	}
}

// A pending rule ignored because cleanup is off needs nothing in LLDAP: the
// group and attribute it names do not exist here.
func TestIgnoredPendingRuleNeedsNothingInLLDAP(t *testing.T) {
	cfg := testkit.Config(t, "cleanup:\n  pending:\n    if: [in-group:pending, lacks:approved=yes]\n")
	if err := Check(context.Background(), cfg, testkit.NewDirectory()); err != nil {
		t.Errorf("check: %v", err)
	}
}

func TestPrepareCreatesWhatIsMissing(t *testing.T) {
	cfg := testkit.Config(t, testkit.SignupTime+"  groups: [pending]\n  attributes:\n    approved: \"no\"\n")
	dir := testkit.NewDirectory()
	var created []string
	if err := Prepare(context.Background(), cfg, dir, func(s string) { created = append(created, s) }); err != nil {
		t.Fatal(err)
	}
	if len(created) != 3 {
		t.Errorf("created %v, want the time attribute, approved and pending", created)
	}
	timeAttr, _ := dir.Attrs.Get("signup-time")
	approved, _ := dir.Attrs.Get("approved")
	if timeAttr.Type != "DATE_TIME" || approved.Type != "STRING" {
		t.Errorf("attributes %v", dir.Attrs)
	}

	created = nil
	if err := Prepare(context.Background(), cfg, dir, func(s string) { created = append(created, s) }); err != nil {
		t.Fatal(err)
	}
	if len(created) != 0 {
		t.Errorf("second run created %v, want nothing", created)
	}
}

// LLDAP treats group names without regard to case, so a config that names
// an existing group in other capitals refers to that group: setup-lldap
// creates no second one, which LLDAP would refuse, and check finds it.
func TestGroupNamesIgnoreCase(t *testing.T) {
	cfg := testkit.Config(t, testkit.SignupTime+"  groups: [Pending]\ncleanup:\n  after: 1h\n  pending:\n    if: [in-group:PENDING, not-in-group:Household]\n")
	dir := testkit.NewDirectory()
	dir.GroupNames["pending"] = 7
	dir.GroupNames["household"] = 8
	var created []string
	if err := Prepare(context.Background(), cfg, dir, func(s string) { created = append(created, s) }); err != nil {
		t.Fatal(err)
	}
	for _, c := range created {
		if strings.Contains(c, "group") {
			t.Errorf("setup-lldap created %s; 'pending' already exists", c)
		}
	}
	if err := Check(context.Background(), cfg, dir); err != nil {
		t.Errorf("check: %v", err)
	}
}

func TestCheckReportsProblems(t *testing.T) {
	cfg := testkit.Config(t, testkit.SignupTime+"  groups: [pending]\ncleanup:\n  after: 1h\n  pending:\n    match: any\n    if: [in-group:pending, not-in-group:houshold, lacks:aproved]\n")
	dir := testkit.NewDirectory()
	dir.Attrs.Add(directory.AttributeSchema{Name: "signup-time", Type: "STRING"})
	err := Check(context.Background(), cfg, dir)
	if err == nil {
		t.Fatal("Check passed")
	}
	for _, want := range []string{"is STRING", "'pending' in signup.groups", "'houshold'", "'aproved'"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error lacks '%s':\n%v", want, err)
		}
	}
}

// setup-lldap creates the attributes custom fields fill, and check requires
// them.
func TestPrepareCreatesFieldAttributes(t *testing.T) {
	cfg := testkit.Config(t, testkit.CustomForm)
	dir := testkit.NewDirectory()
	ctx := context.Background()
	if err := Check(ctx, cfg, dir); err == nil || !strings.Contains(err.Error(), "'Nickname'") || !strings.Contains(err.Error(), "'shirt-size'") {
		t.Errorf("check before setup-lldap: %v, want both attributes named", err)
	}
	var created []string
	if err := Prepare(ctx, cfg, dir, func(s string) { created = append(created, s) }); err != nil {
		t.Fatal(err)
	}
	if len(created) != 2 {
		t.Errorf("created %v, want the two field attributes", created)
	}
}
