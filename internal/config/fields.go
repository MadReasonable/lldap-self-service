package config

import (
	"errors"
	"fmt"
	"slices"
	"sort"

	"github.com/MadReasonable/lldap-self-service/internal/directory"
)

// FieldConfig is one entry of signup.form: the LLDAP user attribute the
// field fills, by LLDAP's own name. The pointers tell a key that was left
// out, which takes the field's default, from one set to an empty or false
// value.
type FieldConfig struct {
	Field    string  `yaml:"field"`
	Label    *string `yaml:"label"`
	Hint     *string `yaml:"hint"`
	Required *bool   `yaml:"required"`
}

// Field is one field of the signup form, filling one LLDAP attribute of the
// new user. In LLDAP every value a user has is an attribute; the service
// handles a few of them itself (see builtinFields), and fills any other
// from a line of text.
type Field struct {
	// Name is the attribute's name lower-cased, as LLDAP compares names,
	// and the input's name and id on the page; LLDAP keeps attribute names
	// unique, so no two fields share one.
	Name      string
	Builtin   string // the attribute the service handles itself, or ""
	Attribute string // a text attribute, as the config names it, or ""
	Label     string
	Hint      string // shown beside the label, in parentheses the page adds
	Required  bool
}

// Autocomplete is the browser autofill hint for the field's input. The
// username gets none: a browser fills it with a saved identity, often an
// email address, which never passes the username rule.
func (f Field) Autocomplete() string {
	switch f.Builtin {
	case FieldMail:
		return "email"
	case FieldDisplayName:
		return "nickname"
	case FieldFirstName:
		return "given-name"
	case FieldLastName:
		return "family-name"
	case FieldPassword:
		return "new-password"
	}
	return "off"
}

// The attributes the service handles itself, by LLDAP's names (LLDAP 0.6.3,
// from source): user_id, mail and display_name are hardcoded in LLDAP, and
// first_name, last_name and avatar are attributes it creates in every
// database.
const (
	FieldUserID      = "user_id"
	FieldMail        = "mail"
	FieldDisplayName = "display_name"
	FieldFirstName   = "first_name"
	FieldLastName    = "last_name"
	FieldAvatar      = "avatar"
	// FieldPassword is not an attribute, but the password, for
	// password.method form, which LLDAP keeps apart from attributes.
	FieldPassword = "password"
)

// PasswordRepeatName is the name of the box below the password field that
// asks for it again. LLDAP refuses an underscore in a new attribute's name,
// so no custom field can have it.
const PasswordRepeatName = "password_repeat"

// MinPasswordLength is the shortest password a form takes, as LLDAP's own
// pages and its set-password tool require; its LDAP port, which sets the
// password, checks no length (LLDAP 0.6.3, from source).
const MinPasswordLength = 8

// builtinFields gives each attribute the service handles itself its usual
// label and hint. always marks the two LLDAP cannot create a user without,
// which every form has and requires.
var builtinFields = map[string]struct {
	label, hint string
	always      bool
}{
	FieldUserID:      {label: "Username", hint: "a-Z 0-9 .-_", always: true},
	FieldMail:        {label: "Email address", hint: "Password link is sent here", always: true},
	FieldDisplayName: {label: "Display name", hint: "How your name is shown to others"},
	FieldFirstName:   {label: "First name"},
	FieldLastName:    {label: "Last name"},
	FieldAvatar:      {label: "Photo", hint: "JPEG or PNG"},
	FieldPassword:    {label: "Password", hint: "At least 8 characters", always: true},
}

// readOnlyAttributes are LLDAP's own attributes that it sets itself, so no
// form can fill them (LLDAP 0.6.3, from source).
var readOnlyAttributes = []string{"uuid", "creation_date", "modified_date", "password_modified_date"}

// otherNames gives LLDAP's name for a field under the name other tools, and
// earlier versions of this config, give it. The config takes only LLDAP's
// names, so these are config errors that give the right one, not read as a new
// text attribute that setup-lldap would create.
var otherNames = map[string]string{"username": FieldUserID, "email": FieldMail}

// defaultFields is the form when signup.form is left out, with the
// password last for password.method form.
func defaultFields(method string) []FieldConfig {
	yes := true
	fields := []FieldConfig{
		{Field: FieldUserID},
		{Field: FieldDisplayName},
		{Field: FieldMail},
		{Field: FieldFirstName, Required: &yes},
		{Field: FieldLastName},
	}
	if method == MethodForm {
		fields = append(fields, FieldConfig{Field: FieldPassword})
	}
	return fields
}

// resolveFields turns signup.form into the form's fields, in order, filling
// in defaults. A list the form could not be built from is an error. method
// is password.method, since only form has a password field.
func resolveFields(list []FieldConfig, method string) ([]Field, error) {
	if list == nil {
		list = defaultFields(method)
	}
	var fields []Field
	seen := map[string]bool{}
	for i, fc := range list {
		where := fmt.Sprintf("signup.form entry %d", i+1)
		name := directory.NameKey(fc.Field)
		var f Field
		if b, ok := builtinFields[name]; ok {
			f = Field{Name: name, Builtin: name, Label: b.label, Hint: b.hint, Required: b.always}
			switch {
			case name == FieldPassword && method != MethodForm:
				return nil, fmt.Errorf("%s: field 'password' is for password.method form, not '%s'", where, method)
			case name == FieldPassword && fc.Required != nil && !*fc.Required:
				return nil, fmt.Errorf("%s: 'password' cannot be optional; with password.method form, it is the only way to set one", where)
			case b.always && fc.Required != nil && !*fc.Required:
				return nil, fmt.Errorf("%s: '%s' cannot be optional; LLDAP cannot create a user without it", where, fc.Field)
			}
			if name == FieldMail && method == MethodForm {
				f.Hint = "" // no password link is sent
			}
		} else {
			switch {
			case fc.Field == "":
				return nil, fmt.Errorf("%s has no field; name the LLDAP attribute it fills, such as 'field: first_name'", where)
			case otherNames[name] != "":
				return nil, fmt.Errorf("%s: field '%s' is '%s' in LLDAP; name it that", where, fc.Field, otherNames[name])
			case slices.Contains(readOnlyAttributes, name):
				return nil, fmt.Errorf("%s: field '%s' is an attribute LLDAP sets itself, so a form cannot fill it", where, fc.Field)
			case !directory.AttributeNamePattern.MatchString(fc.Field):
				return nil, fmt.Errorf("%s: field '%s' %s", where, fc.Field, directory.AttributeNameRule)
			}
			f = Field{Name: name, Attribute: fc.Field, Label: fc.Field}
		}
		if seen[f.Name] {
			return nil, fmt.Errorf("%s: '%s' is already in the list", where, fc.Field)
		}
		seen[f.Name] = true

		if fc.Label != nil && *fc.Label != "" {
			f.Label = *fc.Label
		}
		if fc.Hint != nil {
			f.Hint = *fc.Hint
		}
		if fc.Required != nil {
			f.Required = *fc.Required
		}
		if f.Hint == "" && !f.Required {
			f.Hint = "optional"
		}
		fields = append(fields, f)
	}
	for _, name := range []string{FieldUserID, FieldMail} {
		if !seen[name] {
			return nil, fmt.Errorf("signup.form has no '%s' field; every form needs it, and its place in the list is its place on the page", name)
		}
	}
	if method == MethodForm && !seen[FieldPassword] {
		return nil, errors.New("signup.form has no 'password' field; password.method form needs it, and its place in the list is its place on the page")
	}
	return fields, nil
}

// TextAttributes lists, in a steady order, the custom attributes a signup
// sets besides the signup time: those the form's custom fields fill, then
// those signup.attributes gives everyone. setup-lldap creates a missing one
// as text, and check requires each to exist.
func (c *Config) TextAttributes() []string {
	var names []string
	for _, f := range c.fields {
		if f.Attribute != "" {
			names = append(names, f.Attribute)
		}
	}
	given := make([]string, 0, len(c.Signup.Attributes))
	for name := range c.Signup.Attributes {
		given = append(given, name)
	}
	sort.Strings(given)
	return append(names, given...)
}

// FormField returns the form's field for builtin, one of the attributes
// the service handles itself, if the form has it.
func (c *Config) FormField(builtin string) (Field, bool) {
	for _, f := range c.fields {
		if f.Builtin == builtin {
			return f, true
		}
	}
	return Field{}, false
}
