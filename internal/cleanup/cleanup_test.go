package cleanup

import (
	"context"
	"errors"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/MadReasonable/lldap-self-service/internal/config"
	"github.com/MadReasonable/lldap-self-service/internal/directory"
	"github.com/MadReasonable/lldap-self-service/internal/setup"
	"github.com/MadReasonable/lldap-self-service/internal/signup"
	"github.com/MadReasonable/lldap-self-service/internal/testkit"
)

// preparedDirectory is a fake LLDAP that has the signup time attribute and
// the named groups, so cleanup's check before each run passes.
func preparedDirectory(groups ...string) *testkit.Directory {
	dir := testkit.NewDirectory()
	dir.Attrs.Add(directory.AttributeSchema{Name: "signup-time", Type: "DATE_TIME"})
	for i, g := range groups {
		dir.GroupNames[g] = 10 + i
	}
	return dir
}

func TestCleanupDeletesOnlyDuePendingSignups(t *testing.T) {
	cfg := testkit.Config(t, testkit.SignupTime+"  groups: [pending]\ncleanup:\n  after: 168h\n  pending:\n    if: [in-group:pending]\n")
	now := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	old := now.Add(-8 * 24 * time.Hour).Format(time.RFC3339)
	recent := now.Add(-2 * 24 * time.Hour).Format(time.RFC3339)

	dir := preparedDirectory("pending", "household")
	add := func(id string, groups []string, signedUp string) {
		u := directory.User{ID: id, Groups: groups, Attributes: directory.AttributeValues{}}
		if signedUp != "" {
			u.Attributes.Set("signup-time", signedUp)
		}
		dir.Accounts[id] = u
	}
	add("old-pending", []string{"pending"}, old)
	add("old-approved", []string{"household"}, old)
	add("recent-pending", []string{"pending"}, recent)
	add("by-hand-pending", []string{"pending"}, "")
	add("bad-time", []string{"pending"}, "yesterday")

	c := New(cfg, dir, dir, testkit.DiscardLog())
	c.now = func() time.Time { return now }
	if err := c.Once(context.Background()); err != nil {
		t.Fatal(err)
	}
	sort.Strings(dir.Deleted)
	if len(dir.Deleted) != 1 || dir.Deleted[0] != "old-pending" {
		t.Errorf("deleted %v, want only old-pending", dir.Deleted)
	}
}

func TestCleanupContinuesPastFailures(t *testing.T) {
	cfg := testkit.Config(t, testkit.SignupTime+"cleanup:\n  after: 1h\n  pending:\n    if: [no-groups]\n")
	dir := preparedDirectory()
	dir.Accounts["a"] = directory.User{ID: "a", Attributes: directory.AttributeValues{"signup-time": {"2020-01-01T00:00:00Z"}}}
	dir.FailDelete = errors.New("boom")
	c := New(cfg, dir, dir, testkit.DiscardLog())
	if err := c.Once(context.Background()); err != nil {
		t.Errorf("Once returned %v; a failed delete should be logged and skipped", err)
	}
}

// With LLDAP's own creation_date as the time attribute, nothing in LLDAP's
// schema changes: setup-lldap creates nothing, a signup sets no time, and
// cleanup reads the date LLDAP records, so it applies to accounts made by
// hand too.
func TestCleanupByCreationDate(t *testing.T) {
	cfg := testkit.Config(t, "signup:\n  time_attribute: creation_date\ncleanup:\n  after: 168h\n  pending:\n    if: [no-groups]\n")
	ctx := context.Background()
	dir := testkit.NewDirectory()
	var created []string
	if err := setup.Prepare(ctx, cfg, dir, func(s string) { created = append(created, s) }); err != nil || len(created) != 0 {
		t.Fatalf("setup-lldap created %v (%v), want nothing", created, err)
	}

	reset := &testkit.Step{}
	s, err := signup.New(cfg, dir, reset, testkit.DiscardLog())
	if err != nil {
		t.Fatal(err)
	}
	if w := testkit.Post(s.Handler(), testkit.Form("new", "new@example.com"), nil); w.Code != 200 {
		t.Fatalf("signup: status %d", w.Code)
	}
	if got := dir.Accounts["new"].Attributes.Get(config.CreationDate); got != nil {
		t.Errorf("the signup set creation_date to %v; LLDAP sets it", got)
	}

	now := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	// As LLDAP returns it, with fractions of a second.
	old := now.Add(-8 * 24 * time.Hour).Format("2006-01-02T15:04:05.000000-07:00")
	recent := now.Add(-time.Hour).Format("2006-01-02T15:04:05.000000-07:00")
	at := func(when string) directory.AttributeValues {
		return directory.AttributeValues{config.CreationDate: {when}}
	}
	dir.Accounts["new"] = directory.User{ID: "new", Attributes: at(recent)}
	dir.Accounts["by-hand-old"] = directory.User{ID: "by-hand-old", Attributes: at(old)}
	dir.Accounts["grouped-old"] = directory.User{ID: "grouped-old", Groups: []string{"household"}, Attributes: at(old)}

	c := New(cfg, dir, dir, testkit.DiscardLog())
	c.now = func() time.Time { return now }
	if err := c.Once(ctx); err != nil {
		t.Fatal(err)
	}
	if len(dir.Deleted) != 1 || dir.Deleted[0] != "by-hand-old" {
		t.Errorf("deleted %v, want only by-hand-old", dir.Deleted)
	}
}

// A member of one of LLDAP's own groups is never deleted, though the rule
// and the age say it should be.
func TestCleanupNeverDeletesLLDAPsOwnGroups(t *testing.T) {
	for _, timeAttr := range []string{"signup-time", config.CreationDate} {
		cfg := testkit.Config(t, "signup:\n  time_attribute: "+timeAttr+"\ncleanup:\n  after: 1h\n  pending:\n    if: [not-in-group:household]\n")
		dir := preparedDirectory("household", "lldap_password_manager", "lldap_strict_readonly")
		old := directory.AttributeValues{}
		old.Set(timeAttr, "2020-01-01T00:00:00Z")
		dir.Accounts["admin"] = directory.User{ID: "admin", Groups: []string{"lldap_admin"}, Attributes: old}
		dir.Accounts["authelia"] = directory.User{ID: "authelia", Groups: []string{"lldap_password_manager"}, Attributes: old}
		dir.Accounts["reader"] = directory.User{ID: "reader", Groups: []string{"LLDAP_Strict_Readonly"}, Attributes: old}
		dir.Accounts["stale"] = directory.User{ID: "stale", Attributes: old}
		if err := New(cfg, dir, dir, testkit.DiscardLog()).Once(context.Background()); err != nil {
			t.Fatal(err)
		}
		if len(dir.Deleted) != 1 || dir.Deleted[0] != "stale" {
			t.Errorf("time attribute %s: deleted %v, want only stale", timeAttr, dir.Deleted)
		}
	}
}

// serve starts even if LLDAP does not match the config, so cleanup checks
// before every run: here the rule names a group LLDAP lacks, which as
// 'not-in-group' would match every signup.
func TestCleanupDeletesNothingIfLLDAPDoesNotMatch(t *testing.T) {
	cfg := testkit.Config(t, testkit.SignupTime+"cleanup:\n  after: 1h\n  pending:\n    if: [not-in-group:housold]\n")
	dir := preparedDirectory("household")
	dir.Accounts["a"] = directory.User{ID: "a", Groups: []string{"household"}, Attributes: directory.AttributeValues{"signup-time": {"2020-01-01T00:00:00Z"}}}
	c := New(cfg, dir, dir, testkit.DiscardLog())
	err := c.Once(context.Background())
	if err == nil || !strings.Contains(err.Error(), "'housold'") {
		t.Errorf("err = %v, want the missing group named", err)
	}
	if len(dir.Deleted) != 0 {
		t.Errorf("deleted %v, want nothing", dir.Deleted)
	}
}
