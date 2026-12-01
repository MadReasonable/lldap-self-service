package serve

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/MadReasonable/lldap-self-service/internal/command"
	"github.com/MadReasonable/lldap-self-service/internal/testkit"
)

// sickStep is a password step whose check fails.
type sickStep struct{ testkit.Step }

func (*sickStep) Healthy(context.Context) error {
	return errors.New("Authelia at 'https://login.example.com': connection refused")
}

// Check reports every problem at once: LLDAP lacking what the config
// names, the password step's own check, and each hook whose program is
// missing; a cleanup hook only with cleanup on, since it is ignored
// otherwise.
func TestCheckReportsEveryProblem(t *testing.T) {
	missing := command.Command{Argv: []string{"/nonexistent/hook"}}
	cfg := testkit.Config(t, "signup:\n  groups: [household]\n")
	cfg.Hooks.Signup.Post = testkit.Hook(missing, "keep")
	cfg.Hooks.Cleanup.Pre = testkit.Hook(missing, "")

	err := Check(context.Background(), cfg, testkit.NewDirectory(), &sickStep{})
	if err == nil {
		t.Fatal("Check found nothing wrong")
	}
	for _, want := range []string{"group 'household'", "connection refused", "hooks.signup.post.command '/nonexistent/hook'"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error lacks '%s':\n%v", want, err)
		}
	}
	if strings.Contains(err.Error(), "hooks.cleanup.pre") {
		t.Errorf("a cleanup hook was checked with cleanup off:\n%v", err)
	}

	cfg = testkit.Config(t, "")
	if err := Check(context.Background(), cfg, testkit.NewDirectory(), &testkit.Step{}); err != nil {
		t.Errorf("a config with nothing missing: %v", err)
	}
}

// The password program is checked once, by the step's own check, not again
// as a hook.
func TestCheckChecksThePasswordProgramOnce(t *testing.T) {
	cfg := testkit.Config(t, "")
	cfg.Password.Method = "command"
	cfg.Password.Argv = []string{"/nonexistent/send-welcome"}
	err := Check(context.Background(), cfg, testkit.NewDirectory(), &testkit.Step{})
	if err != nil {
		t.Errorf("Check checked the password program itself: %v", err)
	}
}
