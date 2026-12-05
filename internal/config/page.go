package config

import "fmt"

// PageConfig is what an installer can change about the service's pages:
// their text, one section per page, named for the page's purpose; the
// files the service serves beside them (see AssetsConfig); the sources
// they may load from (see SourcesConfig); a stylesheet (see
// StylesheetConfig); and an icon (see FaviconConfig).
//
// A page has a fixed set of places where the config can replace the text,
// such as its title or the label of its button. A piece is the text at one
// of those places. Each piece has two keys: its name, for plain text, and
// its name with _file, for the path of a file of HTML; a config sets one
// of them, or neither for the built-in text. Both may hold placeholders
// (see package signup). The files are read when serve starts
// and on each SIGHUP, not here, so show-config needs only the config.
//
// browser_title, the title in the browser's tab, is the exception: a tab
// shows only text, so it has no file.
type PageConfig struct {
	// Assets, Sources, Stylesheet and Favicon apply to every page.
	Assets       AssetsConfig           `yaml:"assets"`
	Sources      SourcesConfig          `yaml:"sources"`
	Stylesheet   StylesheetConfig       `yaml:"stylesheet"`
	Favicon      []FaviconConfig        `yaml:"favicon"`
	Signup       SignupPageConfig       `yaml:"signup"`
	Confirmation ConfirmationPageConfig `yaml:"signup_confirmation"`
}

// SignupPageConfig is the page with the signup form, top to bottom.
type SignupPageConfig struct {
	BrowserTitle string `yaml:"browser_title"`
	Title        string `yaml:"title"`
	TitleFile    string `yaml:"title_file"`
	// Header, Intro and Footer are empty unless given: above the title,
	// between the title and the first field, and below everything.
	Header     string `yaml:"header"`
	HeaderFile string `yaml:"header_file"`
	Intro      string `yaml:"intro"`
	IntroFile  string `yaml:"intro_file"`
	// Button is the label of the button that sends the form, and
	// ButtonBusy its label while a signup is being sent.
	Button         string `yaml:"button"`
	ButtonFile     string `yaml:"button_file"`
	ButtonBusy     string `yaml:"button_busy"`
	ButtonBusyFile string `yaml:"button_busy_file"`
	// RepeatPassword labels the box that asks for the password again, so
	// only password.method form takes it.
	RepeatPassword     string `yaml:"repeat_password"`
	RepeatPasswordFile string `yaml:"repeat_password_file"`
	// SignIn is the line below the form that points to login_url, so it
	// needs one.
	SignIn     string `yaml:"signin"`
	SignInFile string `yaml:"signin_file"`
	Footer     string `yaml:"footer"`
	FooterFile string `yaml:"footer_file"`
}

// ConfirmationPageConfig is the confirmation page, shown after a
// completed signup.
type ConfirmationPageConfig struct {
	BrowserTitle string `yaml:"browser_title"`
	Title        string `yaml:"title"`
	TitleFile    string `yaml:"title_file"`
	Header       string `yaml:"header"`
	HeaderFile   string `yaml:"header_file"`
	// Message is the page's message, in place of the built-in one for
	// the password method.
	Message     string `yaml:"message"`
	MessageFile string `yaml:"message_file"`
	Footer      string `yaml:"footer"`
	FooterFile  string `yaml:"footer_file"`
}

// The pieces that have built-in text a config can show; the others are
// empty, or built into the page because they depend on the signup.
const (
	defaultSignupTitle       = "Sign up"
	defaultButton            = "Sign up"
	defaultButtonBusy        = "Creating your account..."
	defaultRepeatPassword    = "Repeat password"
	defaultConfirmationTitle = "Account created"
)

// Piece is one piece of a page's text as the config gives it: Text, or
// File, or neither for a piece left to the page.
type Piece struct {
	Text string
	File string
}

// Given reports whether the config, or a default, gives the piece.
func (p Piece) Given() bool { return p.Text != "" || p.File != "" }

// The config keys of each page's pieces, without the page's own key.
const (
	PieceTitle          = "title"
	PieceHeader         = "header"
	PieceIntro          = "intro"
	PieceButton         = "button"
	PieceButtonBusy     = "button_busy"
	PieceRepeatPassword = "repeat_password"
	PieceSignIn         = "signin"
	PieceMessage        = "message"
	PieceFooter         = "footer"
)

// The config keys of the pages.
const (
	PageSignup       = "page.signup"
	PageConfirmation = "page.signup_confirmation"
)

// pieceRef is one piece where the config holds it, by its full key, such
// as page.signup.title.
type pieceRef struct {
	key        string
	text, file *string
}

// pieces lists every piece of every page, in page order.
func (p *PageConfig) pieces() []pieceRef {
	s, c := &p.Signup, &p.Confirmation
	return []pieceRef{
		{PageSignup + "." + PieceTitle, &s.Title, &s.TitleFile},
		{PageSignup + "." + PieceHeader, &s.Header, &s.HeaderFile},
		{PageSignup + "." + PieceIntro, &s.Intro, &s.IntroFile},
		{PageSignup + "." + PieceButton, &s.Button, &s.ButtonFile},
		{PageSignup + "." + PieceButtonBusy, &s.ButtonBusy, &s.ButtonBusyFile},
		{PageSignup + "." + PieceRepeatPassword, &s.RepeatPassword, &s.RepeatPasswordFile},
		{PageSignup + "." + PieceSignIn, &s.SignIn, &s.SignInFile},
		{PageSignup + "." + PieceFooter, &s.Footer, &s.FooterFile},
		{PageConfirmation + "." + PieceTitle, &c.Title, &c.TitleFile},
		{PageConfirmation + "." + PieceHeader, &c.Header, &c.HeaderFile},
		{PageConfirmation + "." + PieceMessage, &c.Message, &c.MessageFile},
		{PageConfirmation + "." + PieceFooter, &c.Footer, &c.FooterFile},
	}
}

// Piece returns the piece at key, such as page.signup.title, with its
// default filled in.
func (c *Config) Piece(key string) Piece {
	for _, ref := range c.Page.pieces() {
		if ref.key == key {
			return Piece{Text: *ref.text, File: *ref.file}
		}
	}
	return Piece{}
}

// completePage checks each page's text and fills in the defaults a config
// can show. It runs after completePassword, which settles the method and
// login_url that two of the pieces depend on.
func (c *Config) completePage() error {
	if err := c.completeAssets(); err != nil {
		return err
	}
	if err := c.completeSources(); err != nil {
		return err
	}
	if err := c.completeStylesheet(); err != nil {
		return err
	}
	if err := c.completeFavicon(); err != nil {
		return err
	}
	for _, ref := range c.Page.pieces() {
		if *ref.text != "" && *ref.file != "" {
			return fmt.Errorf("%s and %s_file are both set; give the text, or a file of HTML, not both", ref.key, ref.key)
		}
	}
	s, conf := &c.Page.Signup, &c.Page.Confirmation
	if (s.RepeatPassword != "" || s.RepeatPasswordFile != "") && c.Password.Method != MethodForm {
		return fmt.Errorf("%s.%s labels the second password box, which only password.method form shows, not '%s'", PageSignup, PieceRepeatPassword, c.Password.Method)
	}
	if (s.SignIn != "" || s.SignInFile != "") && c.LoginURL == "" {
		return fmt.Errorf("%s.%s is the line that points to the sign-in page, but login_url is not set", PageSignup, PieceSignIn)
	}

	fill := func(text *string, file, value string) {
		if *text == "" && file == "" {
			*text = value
		}
	}
	fill(&s.Title, s.TitleFile, defaultSignupTitle)
	fill(&s.Button, s.ButtonFile, defaultButton)
	fill(&s.ButtonBusy, s.ButtonBusyFile, defaultButtonBusy)
	if c.Password.Method == MethodForm {
		fill(&s.RepeatPassword, s.RepeatPasswordFile, defaultRepeatPassword)
	}
	fill(&conf.Title, conf.TitleFile, defaultConfirmationTitle)

	// A tab shows the heading's text, unless the heading is a file of HTML,
	// which a tab cannot show; title is "" only then.
	browser := func(browserTitle *string, title, builtin string) {
		switch {
		case *browserTitle != "":
		case title != "":
			*browserTitle = title
		default:
			*browserTitle = builtin
		}
	}
	browser(&s.BrowserTitle, s.Title, defaultSignupTitle)
	browser(&conf.BrowserTitle, conf.Title, defaultConfirmationTitle)
	return nil
}
