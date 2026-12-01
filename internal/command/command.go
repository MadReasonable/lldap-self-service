// Package command runs a program of the installer's own at a point in a
// signup or a cleanup: as the password step, or as a hook before or after
// one. A program is run directly, with no shell, so nothing a person types
// into the form can become shell syntax, and it gets the user it is about as
// JSON on its standard input.
//
// It succeeds by exiting 0 within its timeout. The first line it prints on
// standard output is a message for the person signing up, which the page
// shows where the program decides what they see; its standard error goes to
// the log when it fails.
package command

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/MadReasonable/lldap-self-service/internal/directory"
)

// Command is one program: the program and its arguments, and how long it
// may run before it is killed.
type Command struct {
	Argv    []string
	Timeout time.Duration
}

// Found checks that the command's program exists and can be run; key is
// where it is in the config, for the error. The program can appear or go
// while the service runs, so this is a check, not a reason to refuse to
// start.
func (c Command) Found(key string) error {
	if _, err := exec.LookPath(c.Argv[0]); err != nil {
		var notFound *exec.Error
		if errors.As(err, &notFound) {
			err = notFound.Err
		}
		return fmt.Errorf("%s.command '%s' cannot be run: %v", key, c.Argv[0], err)
	}
	return nil
}

// Input is the JSON a program gets on its standard input.
type Input struct {
	// Event names the point the program runs at: signup.pre,
	// signup.password, signup.post, cleanup.pre or cleanup.post.
	Event string    `json:"event"`
	User  InputUser `json:"user"`
	// Address is the address the signup came from, as the limits count it;
	// a cleanup has none.
	Address string `json:"address,omitempty"`
	// Password is what the person typed as their password, for
	// password.method form. It is never encoded, so no program is given
	// it.
	Password string `json:"-"`
}

// InputUser is a user as a command sees it: in a signup, as the service
// creates them; in a cleanup, as they are in LLDAP. Attribute names are
// lower-case, and each has a list of values, as in LLDAP. The avatar is left
// out, since it is a photo of up to tens of kilobytes that no command needs
// in order to act on the user.
type InputUser struct {
	ID          string              `json:"id"`
	Email       string              `json:"email"`
	DisplayName string              `json:"display_name"`
	Groups      []string            `json:"groups"`
	Attributes  map[string][]string `json:"attributes"`
}

// NewInputUser is u as a program sees it.
func NewInputUser(u directory.User) InputUser {
	in := InputUser{ID: u.ID, Email: u.Email, DisplayName: u.DisplayName, Groups: u.Groups, Attributes: map[string][]string{}}
	if in.Groups == nil {
		in.Groups = []string{}
	}
	for name, values := range u.Attributes {
		if name != "avatar" { // LLDAP's photo attribute
			in.Attributes[name] = values
		}
	}
	return in
}

// Limits on what is kept of a command's output: the message needs one line,
// and the log needs enough of standard error to say what went wrong.
const (
	maxOutputBytes   = 4 << 10
	maxMessageRunes  = 200
	commandWaitDelay = time.Second
)

// Run runs the command with in as its input, and returns its message, the
// first line it printed, even when it fails. It is killed at its timeout or
// when ctx ends, whichever comes first.
func (c Command) Run(ctx context.Context, in Input) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()
	input, err := json.Marshal(in)
	if err != nil {
		return "", err
	}
	cmd := exec.CommandContext(ctx, c.Argv[0], c.Argv[1:]...)
	cmd.Stdin = bytes.NewReader(input)
	var stdout, stderr cappedBuffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	killGroupOnCancel(cmd)
	// A child the command started may keep its output open after the
	// command exits; WaitDelay stops Run waiting on it.
	cmd.WaitDelay = commandWaitDelay
	err = cmd.Run()
	message := firstLine(stdout.String())

	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return message, fmt.Errorf("command '%s' did not finish within %s and was killed", c.Argv[0], c.Timeout)
	case err != nil:
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			err = fmt.Errorf("command '%s' failed: %s", c.Argv[0], exit.ProcessState)
		} else {
			err = fmt.Errorf("command '%s': %w", c.Argv[0], err)
		}
		if detail := strings.TrimSpace(stderr.String()); detail != "" {
			err = fmt.Errorf("%w: %s", err, detail)
		}
		return message, err
	}
	return message, nil
}

// firstLine is the first line of s that is not blank, as text safe to put
// on a page: valid UTF-8, without control characters, and at most
// maxMessageRunes long.
func firstLine(s string) string {
	for line := range strings.SplitSeq(s, "\n") {
		line = strings.TrimSpace(strings.ToValidUTF8(line, ""))
		if line == "" {
			continue
		}
		line = strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return -1
			}
			return r
		}, line)
		if utf8.RuneCountInString(line) > maxMessageRunes {
			line = string([]rune(line)[:maxMessageRunes])
		}
		return line
	}
	return ""
}

// cappedBuffer keeps the first maxOutputBytes written to it and discards
// the rest, while still accepting it, so a command that prints a lot is
// neither blocked nor kept in memory. The buffer is a named field, not
// embedded: an embedded bytes.Buffer would lend the type its ReadFrom, which
// io.Copy, and so os/exec, uses in place of Write, reading everything.
type cappedBuffer struct{ buf bytes.Buffer }

func (b *cappedBuffer) Write(p []byte) (int, error) {
	if room := maxOutputBytes - b.buf.Len(); room > 0 {
		b.buf.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

func (b *cappedBuffer) String() string { return b.buf.String() }
