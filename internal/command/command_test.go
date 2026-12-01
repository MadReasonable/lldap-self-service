package command_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MadReasonable/lldap-self-service/internal/command"
	"github.com/MadReasonable/lldap-self-service/internal/directory"
	"github.com/MadReasonable/lldap-self-service/internal/testkit"
)

func TestCommandGetsInput(t *testing.T) {
	c, saved := testkit.RecordingScript(t, 0)
	u := directory.User{ID: "alice", Email: "alice@example.com", DisplayName: "Alice", Attributes: directory.AttributeValues{}}
	u.Attributes.Set("Nickname", "Al")
	u.Attributes.Set("avatar", "base64 photo")
	if _, err := c.Run(context.Background(), command.Input{Event: "signup.pre", User: command.NewInputUser(u), Address: "192.0.2.1"}); err != nil {
		t.Fatal(err)
	}
	in, _ := testkit.ReadInput(t, saved)
	if in.Event != "signup.pre" || in.Address != "192.0.2.1" || in.User.ID != "alice" || in.User.Email != "alice@example.com" || in.User.DisplayName != "Alice" {
		t.Errorf("input = %+v", in)
	}
	if got := in.User.Attributes["nickname"]; len(got) != 1 || got[0] != "Al" {
		t.Errorf("attributes = %v, want nickname, lower-cased, as a list", in.User.Attributes)
	}
	if _, ok := in.User.Attributes["avatar"]; ok {
		t.Error("the avatar was passed to the command")
	}
	if in.User.Groups == nil {
		t.Error("groups is null, want an empty list")
	}
}

// The message is the first line that is not blank, made safe for a page.
func TestCommandMessage(t *testing.T) {
	c := testkit.Script(t, `printf '  \n  Welcome, \033[1mfriend\033[0m  \nsecond line\n'`)
	message, err := c.Run(context.Background(), command.Input{})
	if err != nil || message != "Welcome, [1mfriend[0m" {
		t.Errorf("message '%s' (%v), want the first line without control characters", message, err)
	}

	long := testkit.Script(t, `printf '%0300d\n' 0`)
	if message, _ := long.Run(context.Background(), command.Input{}); len(message) != 200 {
		t.Errorf("message of %d characters, want it cut to %d", len(message), 200)
	}
}

// A failure names the program and its exit status, includes what it wrote
// to standard error, and still returns its message.
func TestCommandFailure(t *testing.T) {
	c := testkit.Script(t, "echo 'That address is not allowed.'\necho 'blocked by list' >&2\nexit 3")
	message, err := c.Run(context.Background(), command.Input{})
	if err == nil || !strings.Contains(err.Error(), "exit status 3") || !strings.Contains(err.Error(), "blocked by list") || !strings.Contains(err.Error(), c.Argv[0]) {
		t.Errorf("error %v, want the program, its status and its standard error", err)
	}
	if message != "That address is not allowed." {
		t.Errorf("message '%s', want the first line of standard output", message)
	}
}

// Only the first 4 KiB of a program's output is kept, however much it
// prints: its standard error goes into the error, so the error stays short.
func TestCommandOutputCapped(t *testing.T) {
	c := testkit.Script(t, "head -c 100000 /dev/zero | tr '\\0' x >&2\nexit 1")
	_, err := c.Run(context.Background(), command.Input{})
	if err == nil {
		t.Fatal("the program failed, but Run returned no error")
	}
	if n := len(err.Error()); n > 5000 {
		t.Errorf("error of %d bytes; want standard error cut to 4 KiB", n)
	}
}

// At its timeout a command is killed with the programs it started, so none
// is left running.
func TestCommandTimeout(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "still-running")
	c := testkit.Script(t, "(sleep 1; touch '"+marker+"') &\nsleep 10")
	c.Timeout = 200 * time.Millisecond
	start := time.Now()
	_, err := c.Run(context.Background(), command.Input{})
	if err == nil || !strings.Contains(err.Error(), "did not finish within 200ms") {
		t.Errorf("error %v, want the timeout", err)
	}
	if took := time.Since(start); took > time.Second {
		t.Errorf("Run took %s; the command and its children should be killed at its timeout", took)
	}
	time.Sleep(1500 * time.Millisecond)
	if _, err := os.Stat(marker); err == nil {
		t.Error("a program the command started was still running after its timeout")
	}
}

func TestCommandFound(t *testing.T) {
	if err := testkit.Script(t, "exit 0").Found("hooks.signup.pre"); err != nil {
		t.Errorf("an existing script: %v", err)
	}
	missing := command.Command{Argv: []string{"/nonexistent/hook"}}
	if err := missing.Found("hooks.signup.pre"); err == nil || !strings.Contains(err.Error(), "hooks.signup.pre.command '/nonexistent/hook'") {
		t.Errorf("a missing program: %v, want an error naming the key and program", err)
	}
}
