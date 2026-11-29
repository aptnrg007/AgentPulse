package cli

import (
	"strings"
	"testing"
)

func TestPolicyCommands(t *testing.T) {
	sandbox(t)
	if out := execute(t, "policy", "show"); !strings.Contains(out, ": skip (") {
		t.Errorf("default: %s", out)
	}
	if out := execute(t, "policy", "set", "prompts", "block"); !strings.Contains(out, "applies to Claude Code") {
		t.Errorf("set: %s", out)
	}
	if out := execute(t, "policy", "show"); !strings.Contains(out, ": block (") || !strings.Contains(out, "Notices: off") {
		t.Errorf("show: %s", out)
	}
	// Setting one keeps the other.
	execute(t, "policy", "set", "notices", "on")
	execute(t, "policy", "set", "prompts", "warn")
	if out := execute(t, "policy", "show"); !strings.Contains(out, ": warn (") || !strings.Contains(out, "Notices: on") {
		t.Errorf("both: %s", out)
	}
	for _, args := range [][]string{{"policy", "set", "prompts", "deny"}, {"policy", "set", "tools", "block"}, {"policy", "set", "notices", "yes"}} {
		cmd := New()
		cmd.SetOut(&strings.Builder{})
		cmd.SetErr(&strings.Builder{})
		cmd.SetArgs(args)
		if err := cmd.ExecuteContext(t.Context()); err == nil {
			t.Errorf("%v was accepted", args)
		}
	}
}
