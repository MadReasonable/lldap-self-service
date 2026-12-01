package cleanup

import (
	"context"
	"testing"

	"github.com/MadReasonable/lldap-self-service/internal/command"
	"github.com/MadReasonable/lldap-self-service/internal/config"
	"github.com/MadReasonable/lldap-self-service/internal/directory"
	"github.com/MadReasonable/lldap-self-service/internal/testkit"
)

import ()

func TestCleanupHooks(t *testing.T) {
	cfg := testkit.Config(t, testkit.SignupTime+"cleanup:\n  after: 1h\n  pending:\n    if: [no-groups]\n")
	old := directory.AttributeValues{"signup-time": {"2020-01-01T00:00:00Z"}}
	run := func(pre, post command.Command) (*testkit.Directory, error) {
		dir := preparedDirectory()
		dir.Accounts["alice"] = directory.User{ID: "alice", Email: "alice@example.com", Attributes: old}
		cfg.Hooks.Cleanup = config.HookPair{Pre: testkit.Hook(pre, ""), Post: testkit.Hook(post, "")}
		return dir, New(cfg, dir, dir, testkit.DiscardLog()).Once(context.Background())
	}

	pre, preSaved := testkit.RecordingScript(t, 0)
	postHook, postSaved := testkit.RecordingScript(t, 0)
	dir, err := run(pre, postHook)
	if err != nil || len(dir.Deleted) != 1 {
		t.Fatalf("deleted %v (%v), want alice", dir.Deleted, err)
	}
	for event, saved := range map[string]string{"cleanup.pre": preSaved, "cleanup.post": postSaved} {
		if in, ran := testkit.ReadInput(t, saved); !ran || in.Event != event || in.User.ID != "alice" || in.User.Email != "alice@example.com" || len(in.User.Attributes["signup-time"]) != 1 {
			t.Errorf("%s input %+v (ran %v)", event, in, ran)
		}
	}

	// A pre hook that fails spares the user, and the post hook does not run.
	postHook, postSaved = testkit.RecordingScript(t, 0)
	dir, err = run(testkit.Script(t, "exit 1"), postHook)
	if _, ran := testkit.ReadInput(t, postSaved); err != nil || len(dir.Deleted) != 0 || ran {
		t.Errorf("deleted %v, post hook ran %v (%v); want alice spared", dir.Deleted, ran, err)
	}

	// A post hook that fails is logged; the user stays deleted.
	dir, err = run(testkit.Script(t, "exit 0"), testkit.Script(t, "exit 1"))
	if err != nil || len(dir.Deleted) != 1 {
		t.Errorf("deleted %v (%v), want alice", dir.Deleted, err)
	}
}
