package privacy

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/aptnrg007/AgentPulse/internal/event"
	"github.com/aptnrg007/AgentPulse/internal/event/eventtest"
	"github.com/aptnrg007/AgentPulse/internal/provider/claude"
)

var (
	awsKey = "AKIA" + "IOSFODNN7EXAMPLE"
	ghKey  = "ghp_" + "FAKE00000000000000000000000000000000"
	dbPass = "Zq8" + "vLm2Rt9x"
)

var at = time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)

func apply(t *testing.T, payload map[string]any, p Policy) (event.Envelope, string) {
	t.Helper()
	payload["session_id"] = "s1"
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	e, err := claude.Normalize(raw, at)
	if err != nil {
		t.Fatal(err)
	}
	Apply(&e, p)
	return e, check(t, e)
}

// check asserts that an applied envelope is valid and returns its encoding.
func check(t *testing.T, e event.Envelope) string {
	t.Helper()
	if err := e.Validate(); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	if err := eventtest.Validate(data); err != nil {
		t.Fatal(err)
	}
	if e.Output != nil {
		t.Error("output was not discarded")
	}
	return string(data)
}

func hits(pairs ...any) []event.DetectorHit {
	out := []event.DetectorHit{}
	for i := 0; i < len(pairs); i += 2 {
		out = append(out, event.DetectorHit{Rule: pairs[i].(string), Count: pairs[i+1].(int)})
	}
	return out
}

func TestApply(t *testing.T) {
	off := Policy{ScanBytes: 1 << 10}
	prompts := Policy{Prompts: true, ScanBytes: 1 << 10}
	inputs := Policy{ToolInputs: true, ScanBytes: 1 << 10}
	prompt := map[string]any{"hook_event_name": "UserPromptSubmit", "prompt": "use " + awsKey + " please"}
	bash := map[string]any{"hook_event_name": "PreToolUse", "tool_name": "Bash",
		"tool_input": map[string]any{"command": "export T=" + ghKey, "description": "private words"}}
	write := map[string]any{"hook_event_name": "PreToolUse", "tool_name": "Write",
		"tool_input": map[string]any{"file_path": "/w/.env", "content": "private words",
			"env": map[string]any{"DB_PASSWORD": dbPass}}}
	read := map[string]any{"hook_event_name": "PostToolUse", "tool_name": "Read",
		"tool_input":    map[string]any{"file_path": "/w/.env"},
		"tool_response": map[string]any{"file": map[string]any{"content": "private words\n" + awsKey + "\nDB_PASSWORD=" + dbPass}}}
	failed := map[string]any{"hook_event_name": "PostToolUseFailure", "tool_name": "Bash",
		"tool_input": map[string]any{"command": "x"}, "error": "Exit code 1\n" + awsKey}

	redactedGH := "export T=ghp_…[REDACTED:secret.github_token]"
	tests := []struct {
		name       string
		payload    map[string]any
		policy     Policy
		target     string
		content    string // encoded, empty if dropped
		redactions int
		hits       []event.DetectorHit
	}{
		{"prompt dropped", prompt, off, "", "", 0, hits("secret.aws_access_key", 1)},
		{"prompt captured", prompt, prompts, "",
			`{"prompt":"use AKIA…[REDACTED:secret.aws_access_key] please"}`, 1, hits("secret.aws_access_key", 1)},
		{"capturing prompts does not capture inputs", bash, prompts, redactedGH, "", 1, hits("secret.github_token", 1)},
		{"command redacted in target", bash, off, redactedGH, "", 1, hits("secret.github_token", 1)},
		{"input captured", bash, inputs, redactedGH,
			`{"tool_input":{"command":"` + redactedGH + `","description":"private words"}}`, 2, hits("secret.github_token", 1)},
		{"secret known by its key", write, inputs, "/w/.env",
			`{"tool_input":{"content":"private words","env":{"DB_PASSWORD":"…[REDACTED:secret.assignment]"},"file_path":"/w/.env"}}`,
			1, hits("secret.assignment", 1)},
		{"output scanned and discarded", read, off, "/w/.env", "", 0,
			hits("secret.assignment", 1, "secret.aws_access_key", 1)},
		{"output not kept when capturing", read, inputs, "/w/.env", `{"tool_input":{"file_path":"/w/.env"}}`, 0,
			hits("secret.assignment", 1, "secret.aws_access_key", 1)},
		{"error text scanned", failed, off, "x", "", 0, hits("secret.aws_access_key", 1)},
		{"scan limit", read, Policy{ScanBytes: 10}, "/w/.env", "", 0, hits()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e, encoded := apply(t, tt.payload, tt.policy)
			target, content := "", ""
			if e.Tool != nil {
				target = string(e.Tool.Target)
			}
			if e.Content != nil {
				data, err := json.Marshal(e.Content)
				if err != nil {
					t.Fatal(err)
				}
				content = string(data)
			}
			if target != tt.target || content != tt.content {
				t.Errorf("target %q content %s\nwant   %q content %s", target, content, tt.target, tt.content)
			}
			if e.Privacy.Redactions != tt.redactions || !reflect.DeepEqual(e.Privacy.DetectorHits, tt.hits) {
				t.Errorf("redactions %d hits %v, want %d %v", e.Privacy.Redactions, e.Privacy.DetectorHits, tt.redactions, tt.hits)
			}
			for _, secret := range []string{awsKey, ghKey, dbPass} {
				if strings.Contains(encoded, secret) {
					t.Errorf("%s reached the envelope: %s", secret, encoded)
				}
			}
			if tt.content == "" && strings.Contains(encoded, "private words") {
				t.Errorf("content reached the envelope: %s", encoded)
			}
		})
	}
}

func TestApplyRedactsBeforeTruncating(t *testing.T) {
	// The token straddles the limit: cutting first would keep half of it.
	command := strings.Repeat("a", MaxCommandBytes-20) + " " + ghKey + strings.Repeat(" é", 40)
	e, _ := apply(t, map[string]any{"hook_event_name": "PreToolUse", "tool_name": "Bash",
		"tool_input": map[string]any{"command": command}}, Policy{ScanBytes: 4096})
	got := string(e.Tool.Target)
	if len(got) > MaxCommandBytes || strings.Contains(got, "FAKE0") {
		t.Errorf("len %d: %q", len(got), got)
	}
}

func TestApplyOnFixtures(t *testing.T) {
	paths, err := filepath.Glob("../provider/claude/testdata/[0-9]*/*/*.json")
	if err != nil {
		t.Fatal(err)
	}
	policies := map[string]Policy{
		"default":     {ScanBytes: 256 << 10},
		"capture all": {Prompts: true, ToolInputs: true, ScanBytes: 256 << 10},
	}
	planted := []string{awsKey, ghKey}
	seen := 0
	for name, policy := range policies {
		for _, path := range paths {
			if strings.HasSuffix(path, ".golden.json") {
				continue
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var f struct {
				ReceivedAt time.Time       `json:"received_at"`
				Payload    json.RawMessage `json:"payload"`
			}
			if err := json.Unmarshal(data, &f); err != nil {
				t.Fatal(err)
			}
			e, err := claude.Normalize(f.Payload, f.ReceivedAt)
			if err != nil {
				t.Fatal(err)
			}
			Apply(&e, policy)
			encoded := check(t, e)
			for _, secret := range planted {
				if strings.Contains(encoded, secret) {
					t.Errorf("%s, %s: planted secret survived", name, path)
				}
			}
			seen += len(e.Privacy.DetectorHits)
		}
	}
	// Three secrets, planted in one prompt and one Read response, two runs.
	if want := 6 * len(policies); seen != want {
		t.Errorf("detector hit entries = %d, want %d", seen, want)
	}
}

// A long prompt is stored cut, and a secret across the cut is not left behind
// in part.
func TestApplyCutsLongPrompts(t *testing.T) {
	key := "AKIA" + "IOSFODNN7EXAMPLE"
	for _, before := range []int{MaxPromptBytes - 8, MaxPromptBytes + 100, 10} {
		e := event.Envelope{Content: &event.Content{Prompt: strings.Repeat("a ", before/2) + key +
			strings.Repeat(" b", MaxPromptBytes)}}
		Apply(&e, Policy{Prompts: true})
		got := e.Content.Prompt
		if len(got) > MaxPromptBytes+len(truncatedMark) || !strings.HasSuffix(got, truncatedMark) {
			t.Errorf("%d: %d bytes kept", before, len(got))
		}
		if strings.Contains(got, key[4:12]) || e.Privacy.Redactions != 1 || len(e.Privacy.DetectorHits) != 1 {
			t.Errorf("%d: secret kept or not counted: %+v", before, e.Privacy)
		}
	}
}
