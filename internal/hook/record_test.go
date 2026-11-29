package hook

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func recorded(t *testing.T, home, pattern string) (recording, string) {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(home, "raw", pattern, "*.json"))
	if err != nil || len(files) != 1 {
		t.Fatalf("%s: %v %v", pattern, files, err)
	}
	data, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(files[0])
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v %v", info.Mode(), err)
	}
	var r recording
	if err := json.Unmarshal(data, &r); err != nil {
		t.Fatal(err)
	}
	return r, string(data)
}

func TestRecordRedactsBeforeWriting(t *testing.T) {
	home := t.TempDir()
	key := "AKIA" + "IOSFODNN7EXAMPLE"
	password := "Zq8vLm2R" + "t9xKp4Wn"
	for name, payload := range map[string]string{
		"Json":    `{"hook_event_name":"Json","prompt":"use ` + key + `","env":{"DB_PASSWORD":"` + password + `"}}`,
		"Garbage": "not json " + key,
	} {
		environ := []string{"GROK_HOOK_EVENT=PreToolUse", "GROK_SESSION_ID=secret-value",
			"CODEX_HOME=/home/me", "PATH=/bin", "AWS_SECRET_ACCESS_KEY=" + password}
		event := ""
		if name == "Garbage" {
			event = "Garbage"
		}
		if err := record(home, "codex", event, strings.NewReader(payload), environ, time.Now()); err != nil {
			t.Fatal(err)
		}
		r, raw := recorded(t, home, "codex/"+name)
		if strings.Contains(raw, key) || strings.Contains(raw, password) || r.Redacted == 0 {
			t.Errorf("%s: %s", name, raw)
		}
		want := []string{"CODEX_HOME", "GROK_HOOK_EVENT=PreToolUse", "GROK_SESSION_ID"}
		if !slices.Equal(r.Env, want) {
			t.Errorf("env = %v", r.Env)
		}
	}
}

func TestRecordCommand(t *testing.T) {
	tests := []struct {
		name, provider, payload, dir, stdout string
		args                                 []string
	}{
		{"event from the payload", "claude", `{"hook_event_name":"Stop"}`, "claude/Stop", "", nil},
		{"camel case", "grok", `{"hookEventName":"SessionStart"}`, "grok/SessionStart", "", nil},
		{"event from the flag", "antigravity", `{"conversationId":"c"}`, "antigravity/PreInvocation", "{}",
			[]string{"--event", "PreInvocation", "--reply", "{}"}},
		{"unsafe names", "codex", `{"hook_event_name":"../../x"}`, "codex/unknown", "", []string{"--event", "../y"}},
		{"unknown provider", "../etc", `{}`, "", "{}", []string{"--reply", "{}"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("AGENTPULSE_HOME", home)
			out := &strings.Builder{}
			Record(context.Background(), tt.provider, tt.args, strings.NewReader(tt.payload), out)
			if out.String() != tt.stdout {
				t.Errorf("stdout = %q, want %q", out, tt.stdout)
			}
			if tt.dir == "" {
				if _, err := os.Stat(filepath.Join(home, "raw")); !os.IsNotExist(err) {
					t.Error("something was recorded")
				}
				return
			}
			recorded(t, home, tt.dir)
		})
	}
}

// The reply must be sent even when recording is impossible.
func TestRecordRepliesWhenItCannotWrite(t *testing.T) {
	file := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AGENTPULSE_HOME", file)
	out := &strings.Builder{}
	Record(context.Background(), "antigravity", []string{"--reply", "{}"}, strings.NewReader("{}"), out)
	if out.String() != "{}" {
		t.Errorf("stdout = %q", out)
	}
}
