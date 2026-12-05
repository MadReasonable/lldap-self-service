// Package signup serves the signup form and runs each signup: the pre hook,
// creating the user, the password step and the post hook, with the limits
// on how many are attempted.
package signup

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log/slog"
	"net/http"
	"net/mail"
	"net/netip"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/MadReasonable/lldap-self-service/internal/authelia"
	"github.com/MadReasonable/lldap-self-service/internal/avatar"
	"github.com/MadReasonable/lldap-self-service/internal/command"
	"github.com/MadReasonable/lldap-self-service/internal/config"
	"github.com/MadReasonable/lldap-self-service/internal/directory"
	"github.com/MadReasonable/lldap-self-service/internal/password"
)

// Directory is the part of LLDAP a signup uses; *lldap.Client implements
// it, and tests replace it.
type Directory interface {
	UserExists(ctx context.Context, id string) (bool, error)
	EmailInUse(ctx context.Context, email string) (bool, error)
	CreateUser(ctx context.Context, u directory.NewUser) error
	DeleteUser(ctx context.Context, id string) error
	Groups(ctx context.Context) (directory.GroupIDs, error)
	AddUserToGroup(ctx context.Context, id string, group int) error
}

//go:embed page.html
var pageFS embed.FS

var page = template.Must(template.ParseFS(pageFS, "page.html"))

// pageScript is the page's one script. The form works without it.
//
// It shows the username, as typed, as the display name field's placeholder
// while the person types, since a blank display name becomes the username
// as typed; the server sets the same placeholder when it shows the form
// again.
//
// It disables the Sign up button and shows it busy once the form is sent,
// so a slow signup is not sent twice. The browser fires submit only after
// its own checks of the fields pass, so a form it refuses keeps a working
// button. A page the browser restores from its cache, with Back, would keep
// the busy button, so pageshow makes it ready again.
const pageScript = `const u = document.getElementById('user_id'), d = document.getElementById('display_name');` +
	` if (u && d) { const sync = () => { d.placeholder = u.value.trim(); }; u.addEventListener('input', sync); sync(); }` +
	` const f = document.getElementById('signup'), b = document.getElementById('signup-button');` +
	` if (f && b) { const busy = (on) => { b.disabled = on; b.classList.toggle('busy', on); b.setAttribute('aria-busy', on); };` +
	` f.addEventListener('submit', () => busy(true)); window.addEventListener('pageshow', () => busy(false)); }`

// contentSecurityPolicy is the Content-Security-Policy header of every
// page. It allows the page its own inline styles, the one script above by
// its hash, posts to itself, and images, fonts and linked stylesheets from
// the sources the config lists; default-src 'none' refuses everything
// else, such as frames and other scripts.
func contentSecurityPolicy(sources config.SourcesConfig) string {
	// A source as the header writes it: the two words are keywords there,
	// and an origin is itself. The config has checked each one.
	directive := func(name string, always string, list []string) string {
		d := name
		if always != "" {
			d += " " + always
		}
		for _, source := range list {
			switch source {
			case config.SourceSelf:
				d += " 'self'"
			case config.SourceData:
				d += " data:"
			default:
				d += " " + source
			}
		}
		if d == name {
			d += " 'none'"
		}
		return d
	}
	sum := sha256.Sum256([]byte(pageScript))
	return strings.Join([]string{
		"default-src 'none'",
		directive("img-src", "", sources.Images),
		directive("font-src", "", sources.Fonts),
		directive("style-src", "'unsafe-inline'", sources.Stylesheets),
		"script-src 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'",
		"form-action 'self'",
	}, "; ")
}

// Signup serves the form, whose fields the config lists. A signup runs, in
// order: the pre hook, which can refuse it; creating the user and adding
// their groups; the password step; and the post hook. It either completes
// or leaves nothing behind: if a step after creating the user fails, the
// user is deleted again, so a person can retry with the same username. The
// exception is a password step or post hook whose on_failure is keep, which
// leaves the user as it is.
type Signup struct {
	cfg   *config.Config
	dir   Directory
	step  password.Step
	texts *texts
	// stylesheet is the CSS of page.stylesheet.file, "" with none.
	stylesheet template.CSS
	// favicon is the icon of page.favicon, nil with none.
	favicon *favicon
	policy  string // the Content-Security-Policy header
	limiter *Limiter
	proxies []netip.Prefix
	log     *slog.Logger
	now     func() time.Time
}

// New reads the files the config's page text names, the stylesheet and
// the icon, and fails if a piece of that text cannot be shown, if the
// stylesheet cannot go into the page, if the icon is not an image file, or
// if the assets directory the config names is missing; it contacts
// nothing.
func New(cfg *config.Config, dir Directory, step password.Step, log *slog.Logger) (*Signup, error) {
	texts, err := loadTexts(cfg)
	if err != nil {
		return nil, err
	}
	stylesheet, err := loadStylesheet(cfg)
	if err != nil {
		return nil, err
	}
	icon, err := loadFavicon(cfg)
	if err != nil {
		return nil, err
	}
	if err := checkAssets(cfg); err != nil {
		return nil, err
	}
	return &Signup{
		cfg:        cfg,
		dir:        dir,
		step:       step,
		texts:      texts,
		stylesheet: stylesheet,
		favicon:    icon,
		policy:     contentSecurityPolicy(cfg.Page.Sources),
		limiter:    NewLimiter(time.Duration(cfg.Limits.Window), cfg.Limits.PerAddress, cfg.Limits.Total),
		proxies:    cfg.Proxies(),
		log:        log,
		now:        time.Now,
	}, nil
}

// Continue takes over previous's limiter, and the attempts it has counted,
// if the limits are the same, so a config reload cannot be used to reset
// them; with new limits, counting starts again.
func (s *Signup) Continue(previous *Signup) {
	if previous != nil && previous.cfg.Limits == s.cfg.Limits {
		s.limiter = previous.limiter
	}
}

// Handler serves the form at / and refuses cross-origin form posts, so
// another site cannot make a visitor's browser sign someone up. It also
// answers /health, for the health command, without contacting LLDAP: it
// says the service is up, not that signups work. With an assets directory
// in the config, it serves that directory's files under page.assets.url_path,
// and with page.favicon, the icon at /favicon.ico.
func (s *Signup) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.form)
	mux.HandleFunc("POST /{$}", s.submit)
	if assets := s.cfg.Page.Assets; assets.Directory != "" {
		mux.HandleFunc("GET "+assets.URLPath+"/", s.asset)
	}
	if s.favicon != nil {
		mux.HandleFunc("GET "+faviconPath, s.serveFavicon)
	}
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"status":"ok"}` + "\n"))
	})
	return http.NewCrossOriginProtection().Handler(mux)
}

// submission is what a person sent: each text field's value by field name,
// trimmed, the photo if the form has an avatar field, and the password and
// its repeat, as typed, if it has a password field. The password is kept
// out of values, so a page shown again after an error never sends it back
// to the browser.
type submission struct {
	values         map[string]string
	avatar         []byte
	password       string
	passwordRepeat string
	errors         map[string]string // a message per field that is wrong
}

// username is the username as typed, which the pages show and a blank
// display name becomes; id is it lower-cased, the user's ID in LLDAP, which
// the log and the hooks get. The pages show the name the person typed so
// that they recognize it; a sign-in takes it in any case.
func (sub submission) username() string { return sub.values[config.FieldUserID] }
func (sub submission) id() string       { return strings.ToLower(sub.username()) }
func (sub submission) email() string    { return sub.values[config.FieldMail] }

type pageData struct {
	// Text is the page's pieces of text: the form's, or with Done the
	// confirmation's.
	Text      shownText
	LoginURL  string // "" shows no sign-in link
	Method    string // password.method, which decides what the done page says
	Fields    []fieldView
	Multipart bool // the form uploads a file
	ID        string
	Email     string
	Message   string
	// EmailInUse shows a dialog over the filled-in form, pointing to the
	// sign-in page; its Cancel button closes it without a script.
	EmailInUse bool
	Done       bool
	// Kept means the user was created but the password step failed, and
	// on_failure keep left the user without a way to set a password.
	Kept              bool
	MinPasswordLength int
	Script            template.JS
	// Stylesheet is the installer's CSS, after the page's own; with
	// ReplaceDefaults the page leaves out its default styles, so the
	// stylesheet styles it from plain HTML.
	Stylesheet      template.CSS
	ReplaceDefaults bool
	// Favicon links the page to the icon; FaviconSizes is the link's
	// sizes attribute, "" for none.
	Favicon      bool
	FaviconSizes string
}

// fieldView is one field as the page shows it.
type fieldView struct {
	config.Field
	Value       string
	Error       string
	Placeholder string
}

func (s *Signup) render(w http.ResponseWriter, status int, sub submission, d pageData) {
	text := s.texts.signup
	if d.Done {
		text = s.texts.confirmation
	}
	values := Values{Username: sub.username(), Email: sub.email(), DisplayName: sub.values[config.FieldDisplayName], LoginURL: s.cfg.LoginURL}
	if values.DisplayName == "" {
		values.DisplayName = sub.username()
	}
	if d.Done {
		values.CommandMessage = d.Message
	}
	var err error
	if d.Text, err = text.show(values); err != nil {
		s.log.Error("rendering the page's text", "err", err)
	}
	d.LoginURL = s.cfg.LoginURL
	d.Method = s.cfg.Password.Method
	d.ID = sub.username()
	d.Email = sub.email()
	d.MinPasswordLength = config.MinPasswordLength
	d.Script = template.JS(pageScript)
	d.Stylesheet = s.stylesheet
	d.ReplaceDefaults = s.cfg.Page.Stylesheet.Mode == config.StylesheetReplace
	if s.favicon != nil {
		d.Favicon = true
		d.FaviconSizes = s.favicon.sizes
	}
	for _, f := range s.cfg.Fields() {
		v := fieldView{Field: f, Value: sub.values[f.Name], Error: sub.errors[f.Name]}
		switch f.Builtin {
		case config.FieldDisplayName:
			v.Placeholder = sub.username()
		case config.FieldAvatar:
			d.Multipart = true
		}
		d.Fields = append(d.Fields, v)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", s.policy)
	w.WriteHeader(status)
	if err := page.Execute(w, d); err != nil {
		s.log.Error("rendering the page", "err", err)
	}
}

func (s *Signup) form(w http.ResponseWriter, r *http.Request) {
	s.render(w, http.StatusOK, submission{}, pageData{})
}

// maxFormBytes bounds the text of a submission; a form with an avatar field
// also accepts one photo of up to avatar.MaxBytes.
const maxFormBytes = 16 << 10

func (s *Signup) submit(w http.ResponseWriter, r *http.Request) {
	sub, err := s.read(w, r)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			s.render(w, http.StatusRequestEntityTooLarge, submission{}, pageData{
				Message: fmt.Sprintf("That was too much to send. A photo can be up to %d MB.", avatar.MaxBytes>>20),
			})
			return
		}
		http.Error(w, "The form could not be read.", http.StatusBadRequest)
		return
	}
	addr := clientAddr(r, s.proxies)
	log := s.log.With("user", sub.id(), "email", sub.email(), "addr", addr)

	if sub.errors = s.validate(sub); len(sub.errors) > 0 {
		log.Info("signup", "outcome", outcomeInvalid)
		s.render(w, http.StatusBadRequest, sub, pageData{})
		return
	}
	if !s.limiter.Allow(addr) {
		log.Warn("signup", "outcome", outcomeLimited)
		s.render(w, http.StatusTooManyRequests, sub, pageData{Message: "Too many signups have been tried recently. Try again later."})
		return
	}
	// Scaling the photo is the one costly step, so it comes after the limits.
	if sub.avatar != nil {
		if sub.avatar, err = avatar.Prepare(sub.avatar); err != nil {
			log.Info("signup", "outcome", outcomeInvalid, "err", err)
			sub.errors = map[string]string{config.FieldAvatar: avatarMessage(err)}
			s.render(w, http.StatusBadRequest, sub, pageData{})
			return
		}
	}

	outcome, message, err := s.create(r.Context(), sub, addr)
	switch outcome {
	case outcomeCreated:
		if err != nil { // a post hook failed, and on_failure keep left the user
			log.Warn("signup", "outcome", outcome, "err", err)
		} else {
			log.Info("signup", "outcome", outcome)
		}
		s.render(w, http.StatusOK, sub, pageData{Done: true, Message: message})
	case outcomeKept:
		log.Error("signup", "outcome", outcome, "err", err)
		s.render(w, http.StatusOK, sub, pageData{Done: true, Kept: true, Message: message})
	case outcomeRefused:
		log.Warn("signup", "outcome", outcome, "err", err)
		if message == "" {
			message = "Your account could not be created."
		}
		s.render(w, http.StatusForbidden, sub, pageData{Message: message})
	case outcomeTaken:
		log.Info("signup", "outcome", outcome)
		sub.errors = map[string]string{config.FieldUserID: "That username is taken. Choose another."}
		s.render(w, http.StatusConflict, sub, pageData{})
	case outcomeEmailInUse:
		log.Info("signup", "outcome", outcome)
		s.render(w, http.StatusConflict, sub, pageData{EmailInUse: true})
	case outcomeResetLimited:
		log.Warn("signup", "outcome", outcome)
		s.render(w, http.StatusServiceUnavailable, sub, pageData{Message: "Too many signups are being sent right now. Try again in a few minutes."})
	default:
		log.Error("signup", "outcome", outcome, "err", err)
		if message == "" {
			message = "Your account could not be created. Try again later."
		}
		s.render(w, http.StatusInternalServerError, sub, pageData{Message: message})
	}
}

// read takes the form's fields from the request, and nothing else in it.
func (s *Signup) read(w http.ResponseWriter, r *http.Request) (submission, error) {
	sub := submission{values: map[string]string{}}
	limit := int64(maxFormBytes)
	_, hasAvatar := s.cfg.FormField(config.FieldAvatar)
	if hasAvatar {
		limit += avatar.MaxBytes
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		if err := r.ParseMultipartForm(limit); err != nil {
			return sub, err
		}
	} else if err := r.ParseForm(); err != nil {
		return sub, err
	}
	for _, f := range s.cfg.Fields() {
		switch f.Builtin {
		case config.FieldAvatar:
		case config.FieldPassword:
			// Taken as typed: spaces at either end are part of a password.
			sub.password = r.PostForm.Get(f.Name)
			sub.passwordRepeat = r.PostForm.Get(config.PasswordRepeatName)
		default:
			sub.values[f.Name] = strings.TrimSpace(r.PostForm.Get(f.Name))
		}
	}
	if hasAvatar && r.MultipartForm != nil {
		if files := r.MultipartForm.File[config.FieldAvatar]; len(files) > 0 && files[0].Size > 0 {
			file, err := files[0].Open()
			if err != nil {
				return sub, err
			}
			defer file.Close()
			if sub.avatar, err = io.ReadAll(file); err != nil {
				return sub, err
			}
		}
	}
	return sub, nil
}

// Usernames are what LLDAP and the services behind it handle without
// surprises: letters, digits, dots, hyphens and underscores, starting with a
// letter or digit, checked after lower-casing, since LLDAP stores user IDs
// lower-case.
var UsernamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,31}$`)

const maxTextRunes = 100

// validate checks every field of the form and returns a message for each
// one that is wrong, so the page can show them all at once.
func (s *Signup) validate(sub submission) map[string]string {
	errs := map[string]string{}
	for _, f := range s.cfg.Fields() {
		value := sub.values[f.Name]
		switch f.Builtin {
		case config.FieldUserID:
			if !UsernamePattern.MatchString(sub.id()) {
				errs[f.Name] = "Use 2 to 32 letters, digits, dots, hyphens or underscores, starting with a letter or digit."
			}
		case config.FieldMail:
			if addr, err := mail.ParseAddress(value); err != nil || addr.Name != "" || addr.Address != value || len(value) > 254 {
				errs[f.Name] = "Enter an email address, such as name@example.com."
			}
		case config.FieldPassword:
			switch {
			case utf8.RuneCountInString(sub.password) < config.MinPasswordLength:
				errs[f.Name] = fmt.Sprintf("Use at least %d characters.", config.MinPasswordLength)
			case sub.password != sub.passwordRepeat:
				errs[f.Name] = "The passwords don't match."
			}
		case config.FieldAvatar:
			switch {
			case sub.avatar == nil && f.Required:
				errs[f.Name] = "Required."
			case sub.avatar != nil:
				if err := avatar.Check(sub.avatar); err != nil {
					errs[f.Name] = avatarMessage(err)
				}
			}
		default: // a name, or a custom attribute: free text
			switch {
			case value == "" && f.Required:
				errs[f.Name] = "Required."
			case utf8.RuneCountInString(value) > maxTextRunes || strings.IndexFunc(value, unicode.IsControl) >= 0:
				errs[f.Name] = fmt.Sprintf("Use up to %d characters.", maxTextRunes)
			}
		}
	}
	return errs
}

// avatarMessage is what the page says about a photo that was not used.
func avatarMessage(err error) string {
	var refused avatar.Error
	if errors.As(err, &refused) {
		return refused.Error()
	}
	return "That photo could not be used. Choose another."
}

// outcome names how a signup ended, for its log line, where it is the
// outcome= value, and for the page submit shows.
type outcome string

const (
	outcomeCreated      outcome = "created"
	outcomeKept         outcome = "kept" // created, but the password step failed and on_failure keep left the user
	outcomeInvalid      outcome = "invalid"
	outcomeLimited      outcome = "limited"
	outcomeRefused      outcome = "refused" // by the pre hook
	outcomeTaken        outcome = "taken"
	outcomeEmailInUse   outcome = "email-in-use"
	outcomeResetLimited outcome = "reset-limited"
	outcomeFailed       outcome = "failed"
)

// create runs a signup's steps and names its outcome, with the message a
// command printed for the person, if any. addr is the client address,
// which the commands get.
func (s *Signup) create(ctx context.Context, sub submission, addr string) (outcome, string, error) {
	id := sub.id()
	groups, err := s.groupIDs(ctx)
	if err != nil {
		return outcomeFailed, "", err
	}
	if exists, err := s.dir.UserExists(ctx, id); err != nil {
		return outcomeFailed, "", err
	} else if exists {
		return outcomeTaken, "", nil
	}
	if inUse, err := s.dir.EmailInUse(ctx, sub.email()); err != nil {
		return outcomeFailed, "", err
	} else if inUse {
		return outcomeEmailInUse, "", nil
	}
	user := s.newUser(sub)

	// A command runs to its end or its timeout whatever the person does, so
	// closing the page cannot stop one halfway through sending an email.
	cmdCtx := context.WithoutCancel(ctx)
	in := command.Input{User: command.NewInputUser(user.AsUser(s.cfg.Signup.Groups)), Address: addr, Password: sub.password}
	if pre := s.cfg.Hooks.Signup.Pre; pre != nil {
		in.Event = "signup.pre"
		if message, err := pre.Command().Run(cmdCtx, in); err != nil {
			return outcomeRefused, message, err
		}
	}

	if err := s.dir.CreateUser(ctx, user); err != nil {
		return outcomeFailed, "", err
	}
	// Adding groups is part of creating the user, so it is not a step a
	// keep can leave half done.
	for _, gid := range groups {
		if err := s.dir.AddUserToGroup(ctx, id, gid); err != nil {
			return outcomeFailed, "", s.undo(id, err)
		}
	}

	in.Event = "signup.password"
	message, err := s.step.Start(cmdCtx, in)
	if err != nil {
		if s.cfg.Password.OnFailure == config.OnFailureKeep {
			return outcomeKept, message, err
		}
		err = s.undo(id, err)
		if errors.Is(err, authelia.ErrResetLimited) {
			return outcomeResetLimited, "", err
		}
		return outcomeFailed, message, err
	}

	if post := s.cfg.Hooks.Signup.Post; post != nil {
		in.Event = "signup.post"
		if _, err := post.Command().Run(cmdCtx, in); err != nil {
			if post.OnFailure == config.OnFailureUndo {
				return outcomeFailed, "", s.undo(id, err)
			}
			return outcomeCreated, message, err
		}
	}
	return outcomeCreated, message, nil
}

// newUser is the user a submission creates: the form's values, the
// attributes the config gives every signup, and the signup time if one is
// recorded. A blank display name, or a form without the field, gives the
// username as typed, keeping its case. It is applied only here, so a page
// shown again after an error keeps the field as the person left it.
func (s *Signup) newUser(sub submission) directory.NewUser {
	user := directory.NewUser{
		ID:          sub.id(),
		Email:       sub.email(),
		DisplayName: sub.values[config.FieldDisplayName],
		FirstName:   sub.values[config.FieldFirstName],
		LastName:    sub.values[config.FieldLastName],
		Avatar:      sub.avatar,
		Attributes:  map[string]string{},
	}
	if user.DisplayName == "" {
		user.DisplayName = sub.username()
	}
	for _, f := range s.cfg.Fields() {
		if value := sub.values[f.Name]; f.Attribute != "" && value != "" {
			user.Attributes[f.Attribute] = value
		}
	}
	for name, value := range s.cfg.Signup.Attributes {
		user.Attributes[name] = value
	}
	if s.cfg.Signup.RecordsTime() {
		user.Attributes[s.cfg.Signup.TimeAttribute] = s.now().UTC().Format(time.RFC3339)
	}
	return user
}

// groupIDs looks up the signup groups' IDs before anything is created, so a
// missing group fails the signup without leaving a user behind.
func (s *Signup) groupIDs(ctx context.Context) ([]int, error) {
	if len(s.cfg.Signup.Groups) == 0 {
		return nil, nil
	}
	all, err := s.dir.Groups(ctx)
	if err != nil {
		return nil, err
	}
	ids := make([]int, 0, len(s.cfg.Signup.Groups))
	for _, name := range s.cfg.Signup.Groups {
		id, ok := all.ID(name)
		if !ok {
			return nil, fmt.Errorf("signup group '%s' does not exist in LLDAP; run setup-lldap", name)
		}
		ids = append(ids, id)
	}
	return ids, nil
}

// undo deletes a user whose signup failed after it was created. It uses a
// context of its own, so a person closing the page does not stop it.
func (s *Signup) undo(id string, cause error) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := s.dir.DeleteUser(ctx, id); err != nil {
		return fmt.Errorf("%w; deleting the user again also failed, so delete '%s' in LLDAP by hand: %v", cause, id, err)
	}
	return cause
}
