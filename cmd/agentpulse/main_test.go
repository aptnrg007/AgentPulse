package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunExitCodes(t *testing.T) {
	tests := []struct {
		name  string
		args  []string
		stdin string
		want  int
	}{
		{"claude", []string{"hook", "claude"}, `{"hook_event_name":"Stop"}`, 0},
		{"claude garbage", []string{"hook", "claude"}, "\x00\xff{{{", 0},
		{"unknown hook", []string{"hook", "nope"}, "", 0},
		{"bare hook", []string{"hook"}, "", 0},
		{"no args prints help", []string{}, "", 0},
		{"unknown command", []string{"nope"}, "", 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("AGENTPULSE_HOME", t.TempDir())
			var out strings.Builder
			if got := run(t.Context(), tt.args, strings.NewReader(tt.stdin), &out, io.Discard); got != tt.want {
				t.Errorf("exit = %d, want %d", got, tt.want)
			}
			if len(tt.args) > 0 && tt.args[0] == "hook" && out.Len() != 0 {
				t.Errorf("hook wrote to stdout: %q", out.String())
			}
		})
	}
}

func TestRunExitsZeroWhenHomeIsUnwritable(t *testing.T) {
	file := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AGENTPULSE_HOME", file)
	if got := run(t.Context(), []string{"hook", "claude"}, strings.NewReader("{}"), io.Discard, io.Discard); got != 0 {
		t.Errorf("exit = %d, want 0", got)
	}
}
