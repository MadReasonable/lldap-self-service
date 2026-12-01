// Package directory holds LLDAP's users and schema as the service sees them,
// and LLDAP's rules for their names, so that every other package shares one
// model of the directory whether it reads LLDAP, writes it, or only tests
// a user against a rule.
package directory

// User is a directory user as the service sees it: enough to create one and
// to decide whether cleanup deletes one.
type User struct {
	ID          string
	Email       string
	DisplayName string
	Groups      []string
	Attributes  AttributeValues
}

// InGroup reports whether the user is in the group named name, in any case.
func (u User) InGroup(name string) bool {
	for _, g := range u.Groups {
		if SameName(g, name) {
			return true
		}
	}
	return false
}

// NewUser is what the service sends to create a user.
type NewUser struct {
	ID          string
	Email       string
	DisplayName string
	FirstName   string
	LastName    string // "" leaves it unset
	Avatar      []byte // a JPEG, or nil for none
	Attributes  map[string]string
}

// AsUser is the user as LLDAP will hold it once created with groups, apart
// from the avatar.
func (n NewUser) AsUser(groups []string) User {
	u := User{ID: n.ID, Email: n.Email, DisplayName: n.DisplayName, Groups: groups, Attributes: AttributeValues{}}
	if n.FirstName != "" {
		u.Attributes.Set("first_name", n.FirstName)
	}
	if n.LastName != "" {
		u.Attributes.Set("last_name", n.LastName)
	}
	for name, value := range n.Attributes {
		u.Attributes.Set(name, value)
	}
	return u
}

// AttributeSchema is one user attribute in LLDAP's schema.
type AttributeSchema struct {
	Name string
	Type string // STRING, INTEGER, JPEG_PHOTO or DATE_TIME
}
