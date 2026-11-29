package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSetCapturePrompts(t *testing.T) {
	tests := []struct{ name, before, want string }{
		{"no file", "", "[capture]\nprompts = false\n"},
		{"replaces the value", "# mine\n[capture]\n  prompts = true   # keep\ntool_inputs = true\n",
			"# mine\n[capture]\n  prompts = false   # keep\ntool_inputs = true\n"},
		{"adds under the table", "[capture]\ntool_inputs = true\n\n[log]\nlevel = \"warn\"",
			"[capture]\nprompts = false\ntool_inputs = true\n\n[log]\nlevel = \"warn\""},
		{"adds a table", "[log]\nlevel = \"warn\"", "[log]\nlevel = \"warn\"\n\n[capture]\nprompts = false\n"},
		{"dotted", "capture.prompts=true\n[retention]\ndays = 1\n", "capture.prompts=false\n[retention]\ndays = 1\n"},
		{"beside a dotted key", "capture.tool_inputs = true\n", "capture.tool_inputs = true\ncapture.prompts = false\n"},
		{"windows lines", "[capture]\r\nprompts = true\r\n", "[capture]\r\nprompts = false\r\n"},
		{"table at the end", "[capture]", "[capture]\nprompts = false\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := t.TempDir()
			if tt.before != "" {
				if err := os.WriteFile(Path(home), []byte(tt.before), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if err := SetCapturePrompts(home, false); err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(Path(home))
			if err != nil || string(got) != tt.want {
				t.Errorf("got %q %v, want %q", got, err, tt.want)
			}
			if cfg, err := Load(home); err != nil || cfg.Capture.Prompts {
				t.Errorf("loads as %+v %v", cfg.Capture, err)
			}
			info, err := os.Stat(Path(home))
			if err != nil || info.Mode().Perm() != 0o600 {
				t.Errorf("mode %v %v", info.Mode(), err)
			}
			// And back on; again changes nothing.
			for range 2 {
				if err := SetCapturePrompts(home, true); err != nil {
					t.Fatal(err)
				}
			}
			if cfg, err := Load(home); err != nil || !cfg.Capture.Prompts {
				t.Errorf("loads as %+v %v", cfg.Capture, err)
			}
		})
	}
}

func TestSetCapturePromptsRefuses(t *testing.T) {
	for name, content := range map[string]string{
		"broken":       "[capture\n",
		"unknown key":  "[capture]\nprompt = true\n",
		"inline table": "capture = { tool_inputs = true }\n",
		// The lookalike line is text, not the setting.
		"inside a string": "[log]\nlevel = \"\"\"\\\n[capture]\nprompts = true\n\\\ninfo\"\"\"\n",
	} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			path := filepath.Join(home, "config.toml")
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := SetCapturePrompts(home, false); err == nil {
				got, _ := os.ReadFile(path)
				t.Fatalf("accepted: %q", got)
			}
			if got, err := os.ReadFile(path); err != nil || string(got) != content {
				t.Errorf("file changed: %q %v", got, err)
			}
		})
	}
}
