package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCommands(t *testing.T) {
	tests := []struct {
		name    string
		file    string
		args    []string
		want    []string
		wantErr string
	}{
		{name: "version", args: []string{"version"}, want: []string{"agentpulse dev\n"}},
		{name: "config path", args: []string{"config", "path"}, want: []string{"config.toml\n"}},
		{name: "show defaults", args: []string{"config", "show"},
			want: []string{"prompts = false", "deadline_ms = 250", `idle_timeout = "2h0m0s"`, `level = "info"`}},
		{name: "show overrides", file: "[capture]\ntool_inputs = true\n", args: []string{"config", "show"},
			want: []string{"tool_inputs = true"}},
		{name: "show broken file", file: "nope = 1\n", args: []string{"config", "show"}, wantErr: "unknown keys: nope"},
		{name: "unknown command", args: []string{"nope"}, wantErr: "unknown command"},
		{name: "unknown subcommand", args: []string{"config", "nope"}, wantErr: "unknown command"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("AGENTPULSE_HOME", home)
			if tt.file != "" {
				if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(tt.file), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			cmd := New()
			out, errOut := &strings.Builder{}, &strings.Builder{}
			cmd.SetOut(out)
			cmd.SetErr(errOut)
			cmd.SetArgs(tt.args)
			err := cmd.ExecuteContext(t.Context())

			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want it to contain %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			for _, w := range tt.want {
				if !strings.Contains(out.String(), w) {
					t.Errorf("output lacks %q:\n%s", w, out)
				}
			}
		})
	}
}
