package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/BurntSushi/toml"
)

func TestLoad(t *testing.T) {
	with := func(change func(*Config)) Config {
		c := Default()
		change(&c)
		return c
	}
	tests := []struct {
		name    string
		file    string // empty means no file
		want    Config
		wantErr string
	}{
		{name: "no file", want: Default()},
		{name: "comments only", file: "# nothing\n", want: Default()},
		{
			name: "partial override keeps other defaults",
			file: "[capture]\nprompts = true\n[hook]\ndeadline_ms = 100\n",
			want: with(func(c *Config) { c.Capture.Prompts = true; c.Hook.DeadlineMS = 100 }),
		},
		{
			name: "every key",
			file: "[capture]\nprompts=true\ntool_inputs=true\n[hook]\ndeadline_ms=1\n" +
				"max_stdin_bytes=2\nscan_response_bytes=0\n[sessions]\nidle_timeout=\"90m\"\n[retention]\ndays=0\n[log]\nlevel=\"debug\"\n",
			want: Config{
				Capture:  Capture{Prompts: true, ToolInputs: true},
				Hook:     Hook{DeadlineMS: 1, MaxStdinBytes: 2},
				Sessions: Sessions{IdleTimeout: Duration(90 * time.Minute)},
				Log:      Log{Level: "debug"},
			},
		},
		{name: "unknown key", file: "[capture]\nprompt = true\n", wantErr: "unknown keys: capture.prompt (did you mean capture.prompts?)"},
		{name: "unknown table", file: "[server]\nport = 1\n", wantErr: "unknown keys: server"},
		{name: "bad duration", file: "[sessions]\nidle_timeout = \"2 hours\"\n", wantErr: "parse duration"},
		{name: "duration as number", file: "[sessions]\nidle_timeout = 7200\n", wantErr: "idle_timeout"},
		{name: "negative duration", file: "[sessions]\nidle_timeout = \"-1h\"\n", wantErr: "sessions.idle_timeout is -1h0m0s: it must be positive"},
		{name: "zero deadline", file: "[hook]\ndeadline_ms = 0\n", wantErr: "hook.deadline_ms is 0: it must be positive"},
		{name: "negative retention", file: "[retention]\ndays = -1\n", wantErr: "retention.days is -1: it must be 0 to"},
		{name: "key in the wrong section", file: "[hook]\nlevel = \"info\"\n", wantErr: "hook.level (did you mean log.level?)"},
		{name: "nothing like it", file: "[server]\nport = 1\n", wantErr: "unknown keys: server, server.port"},
		{name: "bad level", file: "[log]\nlevel = \"loud\"\n", wantErr: `log.level is "loud": it must be one of`},
		{name: "wrong type", file: "[capture]\nprompts = \"yes\"\n", wantErr: "prompts"},
		{name: "not toml", file: "[capture\n", wantErr: "load"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := t.TempDir()
			if tt.file != "" {
				if err := os.WriteFile(Path(home), []byte(tt.file), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			got, err := Load(home)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want it to contain %q", err, tt.wantErr)
				}
				// A broken file must never switch content capture on.
				if got != fallback() || got.Capture != (Capture{}) {
					t.Errorf("config on error = %+v, want defaults that capture nothing", got)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestDefaultRoundTripsThroughTOML(t *testing.T) {
	data, err := toml.Marshal(Default())
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	if err := os.WriteFile(Path(home), data, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := Load(home)
	if err != nil || got != Default() {
		t.Errorf("got %+v, err %v\n%s", got, err, data)
	}
}

func TestHome(t *testing.T) {
	user := t.TempDir()
	t.Setenv("HOME", user)
	tests := []struct{ env, want string }{
		{"/somewhere/else", "/somewhere/else"},
		{"", filepath.Join(user, ".agentpulse")},
	}
	for _, tt := range tests {
		t.Setenv("AGENTPULSE_HOME", tt.env)
		got, err := Home()
		if err != nil || got != tt.want {
			t.Errorf("AGENTPULSE_HOME=%q: got %q, %v; want %q", tt.env, got, err, tt.want)
		}
	}
}
