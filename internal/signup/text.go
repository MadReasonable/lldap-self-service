package signup

import (
	"errors"
	"fmt"
	"html/template"
	"os"
	"strings"
	texttemplate "text/template"

	"github.com/MadReasonable/lldap-self-service/internal/config"
)

// Values are the values a piece of page text can name in a placeholder,
// such as {{.Username}}. They are the only interface between an
// installer's text and the service, so a field added here is one to keep.
// Each is "" until the person has typed it: on the form as first shown,
// all but LoginURL are.
type Values struct {
	Username    string // as typed; LLDAP stores it in lower case
	Email       string
	DisplayName string // the username as typed, if the person gave none
	LoginURL    string // login_url, or ""
	// CommandMessage is the line the password program wrote for the
	// person, on the confirmation page; "" on the signup page, and when
	// the program wrote none or the method runs no program.
	CommandMessage string
}

// sampleValues stand in for a person when a piece is tried at startup.
var sampleValues = Values{
	Username:       "alex",
	Email:          "alex@example.com",
	DisplayName:    "Alex",
	LoginURL:       "https://login.example.com",
	CommandMessage: "Your password is on its way.",
}

// piece is one piece of a page's text, ready to show: plain text, which is
// escaped, or a file of HTML, which is the installer's own and is not.
// Either is a Go template over Values, so a person's input is escaped
// wherever a placeholder puts it. The zero piece shows nothing.
type piece struct {
	text *texttemplate.Template
	html *template.Template
	// paragraph wraps plain text in <p>, for a piece that stands as a
	// block of its own; a file brings its own elements.
	paragraph bool
}

// loadPiece builds the piece at key from the config, reading its file, and
// tries it with a person's values and with none, since a page is shown
// both ways; a placeholder that names no value fails here, not in front of
// a person.
func loadPiece(cfg *config.Config, key string, paragraph bool) (piece, error) {
	given := cfg.Piece(key)
	p := piece{paragraph: paragraph}
	var err error
	switch {
	case given.File != "":
		key += "_file"
		var data []byte
		if data, err = os.ReadFile(given.File); err != nil {
			return piece{}, fmt.Errorf("%s: %w", key, err)
		}
		p.html, err = template.New(given.File).Parse(string(data))
	case given.Text != "":
		p.text, err = texttemplate.New(key).Parse(given.Text)
	default:
		return piece{}, nil
	}
	if err == nil {
		_, err = p.render(sampleValues)
	}
	if err == nil {
		_, err = p.render(Values{})
	}
	if err != nil {
		return piece{}, fmt.Errorf("%s: %w; a placeholder is one of {{.Username}}, {{.Email}}, {{.DisplayName}}, {{.LoginURL}} and {{.CommandMessage}}", key, err)
	}
	return p, nil
}

// plain is a text piece as text, for the browser's tab.
func (p piece) plain(v Values) (string, error) {
	if p.text == nil {
		return "", nil
	}
	var out strings.Builder
	err := p.text.Execute(&out, v)
	return out.String(), err
}

// render is the piece as HTML for the page.
func (p piece) render(v Values) (template.HTML, error) {
	if p.html != nil {
		var out strings.Builder
		err := p.html.Execute(&out, v)
		return template.HTML(out.String()), err
	}
	s, err := p.plain(v)
	if err != nil || s == "" {
		return "", err
	}
	s = template.HTMLEscapeString(s)
	if p.paragraph {
		s = "<p>" + s + "</p>"
	}
	return template.HTML(s), nil
}

// pageText is one page's pieces. A page has only some of them, and the
// rest stay empty.
type pageText struct {
	browserTitle   piece
	title          piece
	header         piece
	intro          piece
	button         piece
	buttonBusy     piece
	repeatPassword piece
	signIn         piece
	message        piece
	footer         piece
}

// texts is every page's text.
type texts struct {
	signup, confirmation pageText
}

// loadTexts builds every piece the config gives, and reports every one
// that cannot be shown.
func loadTexts(cfg *config.Config) (*texts, error) {
	var t texts
	var errs []error
	load := func(into *piece, page, name string, paragraph bool) {
		var err error
		if *into, err = loadPiece(cfg, page+"."+name, paragraph); err != nil {
			errs = append(errs, err)
		}
	}
	for _, p := range []struct {
		page string
		text *pageText
	}{{config.PageSignup, &t.signup}, {config.PageConfirmation, &t.confirmation}} {
		load(&p.text.title, p.page, config.PieceTitle, false)
		load(&p.text.header, p.page, config.PieceHeader, true)
		load(&p.text.footer, p.page, config.PieceFooter, true)
	}
	load(&t.signup.intro, config.PageSignup, config.PieceIntro, true)
	load(&t.signup.button, config.PageSignup, config.PieceButton, false)
	load(&t.signup.buttonBusy, config.PageSignup, config.PieceButtonBusy, false)
	load(&t.signup.repeatPassword, config.PageSignup, config.PieceRepeatPassword, false)
	load(&t.signup.signIn, config.PageSignup, config.PieceSignIn, true)
	load(&t.confirmation.message, config.PageConfirmation, config.PieceMessage, true)

	// browser_title is text only, and has no file. Left to follow the
	// title, it is the title's text, which has been tried and reported.
	for _, b := range []struct {
		into  *piece
		key   string
		text  string
		title string
	}{
		{&t.signup.browserTitle, config.PageSignup + ".browser_title", cfg.Page.Signup.BrowserTitle, cfg.Page.Signup.Title},
		{&t.confirmation.browserTitle, config.PageConfirmation + ".browser_title", cfg.Page.Confirmation.BrowserTitle, cfg.Page.Confirmation.Title},
	} {
		if b.text == b.title {
			page := &t.signup
			if b.into == &t.confirmation.browserTitle {
				page = &t.confirmation
			}
			b.into.text = page.title.text
			continue
		}
		parsed, err := texttemplate.New(b.key).Parse(b.text)
		if err == nil {
			b.into.text = parsed
			_, err = b.into.plain(sampleValues)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", b.key, err))
		}
	}
	return &t, errors.Join(errs...)
}

// shownText is a page's pieces as the page template takes them, with the
// person's values filled in.
type shownText struct {
	BrowserTitle   string
	Title          template.HTML
	Header         template.HTML
	Intro          template.HTML
	Button         template.HTML
	ButtonBusy     template.HTML
	RepeatPassword template.HTML
	SignIn         template.HTML
	Message        template.HTML
	Footer         template.HTML
}

// show fills in every piece of the page. loadPiece has tried each one, so
// an error here is one the samples did not reach, such as in a branch
// neither took; the piece is then left out, and the error returned for
// the log.
func (t pageText) show(v Values) (shownText, error) {
	var out shownText
	var errs []error
	var err error
	if out.BrowserTitle, err = t.browserTitle.plain(v); err != nil {
		errs = append(errs, err)
	}
	for _, p := range []struct {
		from piece
		into *template.HTML
	}{
		{t.title, &out.Title},
		{t.header, &out.Header},
		{t.intro, &out.Intro},
		{t.button, &out.Button},
		{t.buttonBusy, &out.ButtonBusy},
		{t.repeatPassword, &out.RepeatPassword},
		{t.signIn, &out.SignIn},
		{t.message, &out.Message},
		{t.footer, &out.Footer},
	} {
		html, err := p.from.render(v)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		*p.into = html
	}
	return out, errors.Join(errs...)
}
