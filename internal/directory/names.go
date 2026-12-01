package directory

import (
	"regexp"
	"strings"
)

// LLDAP compares group names and attribute names without regard to case: it
// keeps a lower-cased copy of each group name, unique and used by its
// filters, and treats attribute names the same way (LLDAP 0.6.3, from
// source). NameKey is that rule, and the types below hold every group or
// attribute the service looks up by name, so nothing else compares names.
func NameKey(name string) string { return strings.ToLower(name) }

// GroupIDs finds a group's ID, which LLDAP's mutations take, by its name.
type GroupIDs map[string]int

func (g GroupIDs) Add(name string, id int) { g[NameKey(name)] = id }

// ID returns the ID of the group named name, in any case.
func (g GroupIDs) ID(name string) (int, bool) {
	id, ok := g[NameKey(name)]
	return id, ok
}

// AttributeSchemas finds a user attribute in LLDAP's schema by its name.
type AttributeSchemas map[string]AttributeSchema

func (a AttributeSchemas) Add(s AttributeSchema) { a[NameKey(s.Name)] = s }

// Get returns the schema of the attribute named name, in any case.
func (a AttributeSchemas) Get(name string) (AttributeSchema, bool) {
	s, ok := a[NameKey(name)]
	return s, ok
}

// AttributeValues holds a user's attribute values by attribute name.
type AttributeValues map[string][]string

func (a AttributeValues) Set(name string, values ...string) { a[NameKey(name)] = values }

// Get returns the values of the attribute named name, in any case.
func (a AttributeValues) Get(name string) []string { return a[NameKey(name)] }

// SameName reports whether two group or attribute names name the same thing.
func SameName(a, b string) bool { return NameKey(a) == NameKey(b) }

// LLDAP accepts only letters, digits and dashes in the name of an attribute
// it creates (LLDAP 0.6.3 refuses others), though its own built-in
// attributes, such as first_name, have underscores. The service creates the
// time attribute and the signup attributes, so their names must follow it.
var AttributeNamePattern = regexp.MustCompile(`^[A-Za-z0-9-]+$`)

const AttributeNameRule = "is not a name LLDAP accepts for a new attribute; use letters, digits and dashes, such as signup-time"
