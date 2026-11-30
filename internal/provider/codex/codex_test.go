package codex

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aptnrg007/AgentPulse/internal/event"
	"github.com/aptnrg007/AgentPulse/internal/event/eventtest"
	"github.com/aptnrg007/AgentPulse/internal/golden"
	"github.com/aptnrg007/AgentPulse/internal/privacy"
)

var at = time.Date(2026, 11, 29, 10, 57, 56, 0, time.UTC)

// fixtures are the recorded payloads, by path.
func fixtures(t testing.TB) map[string][]byte {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join("testdata", "*", "*", "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]byte{}
	for _, path := range paths {
		if strings.HasSuffix(path, ".golden.json") {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var f struct {
			Payload json.RawMessage `json:"payload"`
		}
		if err := json.Unmarshal(data, &f); err != nil {
			t.Fatal(err)
		}
		out[path] = f.Payload
	}
	if len(out) == 0 {
		t.Fatal("no fixtures")
	}
	return out
}

// stored is an envelope as it would be written: redacted, valid, and with no
// planted secret in it.
func stored(t testing.TB, e event.Envelope) []byte {
	t.Helper()
	privacy.Apply(&e, privacy.Policy{Prompts: true, ToolInputs: true, ScanBytes: 1 << 16})
	if err := e.Validate(); err != nil {
		t.Fatal(err)
	}
	data, err := json.MarshalIndent(e, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := eventtest.Validate(data); err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"AKIAIOSFODNN7EXAMPLE", "FAKE00000000", "PRIVATE KEY-----\\n"} {
		if strings.Contains(string(data), secret) {
			t.Errorf("a secret survived: %s", data)
		}
	}
	return append(data, '\n')
}

func TestGolden(t *testing.T) {
	for path, raw := range fixtures(t) {
		e, err := Normalize(raw, at)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if e.Kind == event.ProviderUnknown {
			t.Errorf("%s: unknown kind", path)
		}
		golden.Assert(t, strings.TrimSuffix(path, ".json")+".golden.json", stored(t, e))
		again, err := Normalize(raw, at)
		if err != nil || again.ID != e.ID {
			t.Errorf("%s: the ID is not stable", path)
		}
	}
}

func TestUsageTakesCachedInputOutOfInput(t *testing.T) {
	e, err := Normalize([]byte(`{"session_id":"s","hook_event_name":"PostModelRequest","request_id":"r","attempt_number":1,`+
		`"status":"completed","model":"gpt-6-luna","token_usage":{"input_tokens":14417,"cached_input_tokens":11136,`+
		`"output_tokens":139,"total_tokens":14556}}`), at)
	if err != nil {
		t.Fatal(err)
	}
	u := e.Usage
	if u == nil || *u.Input != 3281 || *u.CacheRead != 11136 || *u.Output != 139 || *u.Total != 14556 {
		t.Fatalf("usage = %+v", u)
	}
	// What is not reported stays absent.
	if u.CacheWrite != nil || u.Reasoning != nil || e.Model.Vendor != "openai" || e.Correlation.RequestID != "r" {
		t.Errorf("usage = %+v model = %+v", u, e.Model)
	}
}

func TestNormalize(t *testing.T) {
	patch := "*** Begin Patch\n*** Update File: notes.txt\n@@\n-old\n+rm -rf /\n*** Add File: .env\n+A=1\n*** End Patch"
	quoted, err := json.Marshal(map[string]string{"command": patch})
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name, payload string
		kind          event.Kind
		category      event.Category
		target        string
	}{
		{"patch", `{"hook_event_name":"PreToolUse","tool_name":"apply_patch","tool_use_id":"t","tool_input":` + string(quoted) + `}`,
			event.ToolStarted, event.FileWrite, "notes.txt"},
		{"web search", `{"hook_event_name":"PreToolUse","tool_name":"webrun","tool_use_id":"t"}`,
			event.ToolStarted, event.Web, ""},
		{"subagent tool", `{"hook_event_name":"PreToolUse","tool_name":"collaborationspawn_agent","tool_use_id":"t"}`,
			event.ToolStarted, event.Agent, ""},
		{"mcp", `{"hook_event_name":"PreToolUse","tool_name":"mcp__fs__read","tool_use_id":"t"}`,
			event.ToolStarted, event.MCP, "fs/read"},
		{"other tool", `{"hook_event_name":"PostToolUse","tool_name":"view_image","tool_use_id":"t","tool_input":{"path":"/x"}}`,
			event.ToolCompleted, event.Other, ""},
		{"no tool name", `{"hook_event_name":"PermissionRequest","tool_input":{"command":1}}`,
			event.PermissionRequested, event.Other, ""},
		{"unknown event", `{"hook_event_name":"SomethingNew"}`, event.ProviderUnknown, "", ""},
		{"wrong types", `{"hook_event_name":"Stop","model":7,"turn_id":[]}`, event.TurnCompleted, "", ""},
		{"interrupt", `{"hook_event_name":"Interrupt"}`, event.TurnFailed, "", ""},
	}
	for _, tt := range tests {
		raw := `{"session_id":"s",` + tt.payload[1:]
		e, err := Normalize([]byte(raw), at)
		if err != nil {
			t.Fatalf("%s: %v", tt.name, err)
		}
		if e.Kind != tt.kind {
			t.Errorf("%s: kind %s", tt.name, e.Kind)
		}
		if tt.category != "" && (e.Tool == nil || e.Tool.Category != tt.category || string(e.Tool.Target) != tt.target) {
			t.Errorf("%s: tool %+v", tt.name, e.Tool)
		}
		// No tool result says whether it succeeded.
		if e.Kind == event.ToolCompleted && e.Outcome != nil {
			t.Errorf("%s: outcome %+v", tt.name, e.Outcome)
		}
		stored(t, e)
	}
	for _, raw := range []string{``, `[]`, `{}`, `{"hook_event_name":"Stop"}`} {
		if _, err := Normalize([]byte(raw), at); err == nil {
			t.Errorf("accepted %q", raw)
		}
	}
}

func TestReadPatch(t *testing.T) {
	files, added := readPatch("*** Begin Patch\r\n*** Update File: a b.txt\r\n*** Move to: c.txt\r\n@@\r\n-x\r\n+y\r\n" +
		"*** Delete File: d\r\n*** End Patch")
	if !slices.Equal(files, []string{"a b.txt", "c.txt", "d"}) || added != "y\n" {
		t.Errorf("%q %q", files, added)
	}
	if files, added := readPatch("+not a patch"); files != nil || added != "" {
		t.Errorf("%q %q", files, added)
	}
}

func FuzzNormalize(f *testing.F) {
	for _, raw := range fixtures(f) {
		f.Add([]byte(raw))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		e, err := Normalize(raw, at)
		if err != nil {
			return
		}
		privacy.Apply(&e, privacy.Policy{ToolInputs: true, ScanBytes: 1 << 16})
		if err := e.Validate(); err != nil && e.Project == nil {
			t.Fatalf("%q: %v", raw, err)
		}
	})
}
