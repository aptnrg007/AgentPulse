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
	if out := execute(t, "policy", "show"); !strings.Contains(out, ": block (") {
		t.Errorf("show: %s", out)
	}
	for _, args := range [][]string{{"policy", "set", "prompts", "deny"}, {"policy", "set", "tools", "block"}} {
		cmd := New()
		cmd.SetOut(&strings.Builder{})
		cmd.SetErr(&strings.Builder{})
		cmd.SetArgs(args)
		if err := cmd.ExecuteContext(t.Context()); err == nil {
			t.Errorf("%v was accepted", args)
		}
	}
}
