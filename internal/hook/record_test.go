package hook

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type stored struct {
	ReceivedAt    string          `json:"received_at"`
	ClaudeVersion *string         `json:"claude_version"`
	Truncated     bool            `json:"truncated"`
	Payload       json.RawMessage `json:"payload"`
}

var testNow = time.UnixMilli(1_795_000_000_123)

func noEnv(string) string { return "" }

func readStored(t *testing.T, path string) stored {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var s stored
	if err := json.Unmarshal(data, &s); err != nil {
		t.Fatalf("recording is not valid JSON: %v", err)
	}
	return s
}

func TestRecord(t *testing.T) {
	tests := []struct {
		name, stdin, dir, payload string
	}{
		{"object", `{"hook_event_name":"PreToolUse","tool_input":{"command":"a && b <c>"}}`,
			"PreToolUse", `{"hook_event_name":"PreToolUse","tool_input":{"command":"a && b <c>"}}`},
		{"nested name ignored", `{"x":{"hook_event_name":"Nope"},"hook_event_name":"Stop"}`,
			"Stop", `{"x":{"hook_event_name":"Nope"},"hook_event_name":"Stop"}`},
		{"no event name", `{"a":1}`, "unknown", `{"a":1}`},
		{"path traversal", `{"hook_event_name":"../../etc"}`, "unknown", `{"hook_event_name":"../../etc"}`},
		{"garbage", "not json {", "unknown", `"not json {"`},
		{"empty", "", "unknown", `""`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := t.TempDir()
			if err := record(strings.NewReader(tt.stdin), home, testNow, noEnv); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(home, "raw", tt.dir, "1795000000123.json")
			s := readStored(t, path)

			var got, want any
			if err := json.Unmarshal(s.Payload, &got); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal([]byte(tt.payload), &want); err != nil {
				t.Fatal(err)
			}
			gotJSON, _ := json.Marshal(got)
			wantJSON, _ := json.Marshal(want)
			if string(gotJSON) != string(wantJSON) {
				t.Errorf("payload = %s, want %s", gotJSON, wantJSON)
			}
			if s.ClaudeVersion != nil || s.Truncated {
				t.Errorf("version = %v, truncated = %v, want nil, false", s.ClaudeVersion, s.Truncated)
			}
			if s.ReceivedAt != testNow.UTC().Format(time.RFC3339Nano) {
				t.Errorf("received_at = %q", s.ReceivedAt)
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm() != 0o600 {
				t.Errorf("mode = %v, want 0600", info.Mode().Perm())
			}
		})
	}
}

func TestRecordTruncatesOversizedInput(t *testing.T) {
	home := t.TempDir()
	stdin := `{"hook_event_name":"PostToolUse","tool_response":"` +
		strings.Repeat("x", MaxStdinBytes) + `"}`
	if err := record(strings.NewReader(stdin), home, testNow, noEnv); err != nil {
		t.Fatal(err)
	}
	s := readStored(t, filepath.Join(home, "raw", "PostToolUse", "1795000000123.json"))
	var payload string
	if err := json.Unmarshal(s.Payload, &payload); err != nil {
		t.Fatal(err)
	}
	if !s.Truncated || len(payload) != MaxStdinBytes {
		t.Errorf("truncated = %v, len = %d, want true, %d", s.Truncated, len(payload), MaxStdinBytes)
	}
}

func TestRecordSameMillisecondKeepsBoth(t *testing.T) {
	home := t.TempDir()
	for range 2 {
		if err := record(strings.NewReader(`{"hook_event_name":"Stop"}`), home, testNow, noEnv); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := os.ReadDir(filepath.Join(home, "raw", "Stop"))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if got, want := strings.Join(names, " "), "1795000000123-1.json 1795000000123.json"; got != want {
		t.Errorf("files = %q, want %q", got, want)
	}
}

func TestClaudeVersion(t *testing.T) {
	tests := []struct {
		name, execPath, aiAgent, want string
	}{
		{"exec path", "/x/claude/versions/2.1.332", "", "2.1.332"},
		{"ai agent", "/usr/bin/claude", "claude-code_2-1-301_agent", "2.1.301"},
		{"neither", "", "something-else", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := map[string]string{"CLAUDE_CODE_EXECPATH": tt.execPath, "AI_AGENT": tt.aiAgent}
			got := ""
			if v := claudeVersion(func(k string) string { return env[k] }); v != nil {
				got = *v
			}
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRunRecordGivesUpOnStalledStdin(t *testing.T) {
	home := t.TempDir()
	t.Setenv("AGENTPULSE_HOME", home)
	r, w := io.Pipe()
	defer w.Close()

	start := time.Now()
	RunRecord(r)
	if elapsed := time.Since(start); elapsed > 4*Deadline {
		t.Errorf("took %v", elapsed)
	}
	log, err := os.ReadFile(filepath.Join(home, "logs", "hook.log"))
	if err != nil || !strings.Contains(string(log), "deadline exceeded") {
		t.Errorf("log = %q, err = %v", log, err)
	}
}
