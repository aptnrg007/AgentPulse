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
		{"record", []string{"hook", "record"}, `{"hook_event_name":"Stop"}`, 0},
		{"record garbage", []string{"hook", "record"}, "\x00\xff{{{", 0},
		{"unknown hook", []string{"hook", "nope"}, "", 0},
		{"bare hook", []string{"hook"}, "", 0},
		{"no args", nil, "", 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("AGENTPULSE_HOME", t.TempDir())
			if got := run(tt.args, strings.NewReader(tt.stdin), io.Discard); got != tt.want {
				t.Errorf("exit = %d, want %d", got, tt.want)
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
	if got := run([]string{"hook", "record"}, strings.NewReader("{}"), io.Discard); got != 0 {
		t.Errorf("exit = %d, want 0", got)
	}
}
