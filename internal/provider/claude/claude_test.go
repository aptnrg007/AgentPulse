package claude

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aptnrg007/AgentPulse/internal/event"
	"github.com/aptnrg007/AgentPulse/internal/event/eventtest"
	"github.com/aptnrg007/AgentPulse/internal/golden"
)

var received = time.Date(2026, 11, 28, 10, 30, 25, 412_999_999, time.UTC)

type fixture struct {
	ReceivedAt time.Time       `json:"received_at"`
	Payload    json.RawMessage `json:"payload"`
}

func fixtures(t testing.TB) map[string]fixture {
	t.Helper()
	paths, err := filepath.Glob("testdata/[0-9]*/*/*.json")
	if err != nil {
		t.Fatal(err)
	}
	all := map[string]fixture{}
	for _, path := range paths {
		if strings.HasSuffix(path, ".golden.json") {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var f fixture
		if err := json.Unmarshal(data, &f); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		all[path] = f
	}
	if len(all) == 0 {
		t.Fatal("no fixtures")
	}
	return all
}

// checkValid checks an envelope against the schema and, without its content,
// which only the privacy policy may keep, against Validate.
func checkValid(t testing.TB, e event.Envelope) []byte {
	t.Helper()
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(e); err != nil {
		t.Fatal(err)
	}
	if err := eventtest.Validate(b.Bytes()); err != nil {
		t.Fatalf("schema: %v\n%s", err, b.Bytes())
	}
	e.Content = nil
	if err := e.Validate(); err != nil {
		t.Fatalf("Validate: %v\n%s", err, b.Bytes())
	}
	return b.Bytes()
}

func TestGolden(t *testing.T) {
	for path, f := range fixtures(t) {
		t.Run(path, func(t *testing.T) {
			e, err := Normalize(f.Payload, f.ReceivedAt)
			if err != nil {
				t.Fatal(err)
			}
			if e.Kind == event.ProviderUnknown {
				t.Error("a recorded event is unmapped")
			}
			golden.Assert(t, strings.TrimSuffix(path, ".json")+".golden.json", checkValid(t, e))
		})
	}
}

func TestNormalize(t *testing.T) {
	// Cases the recordings do not cover.
	type want struct {
		kind     event.Kind
		category event.Category
		target   event.NullString
		err      event.NullString
		data     map[string]any
	}
	tool := func(name, input string) string {
		return `"hook_event_name":"PreToolUse","tool_use_id":"t1","tool_name":"` + name + `","tool_input":` + input
	}
	started := func(category event.Category, target event.NullString) want {
		return want{kind: event.ToolStarted, category: category, target: target}
	}
	tests := []struct {
		name, fields string
		want         want
	}{
		{"unknown hook", `"hook_event_name":"Teleport"`,
			want{kind: event.ProviderUnknown, data: map[string]any{"hook_event_name": "Teleport"}}},
		{"no hook name", `"cwd":"/w"`, want{kind: event.ProviderUnknown, data: map[string]any{"cwd": "/w"}}},
		{"grep", tool("Grep", `{"pattern":"TODO","path":"/w"}`), started(event.Search, "TODO")},
		{"glob", tool("Glob", `{"pattern":"**/*.go"}`), started(event.Search, "**/*.go")},
		{"notebook", tool("NotebookEdit", `{"notebook_path":"/w/a.ipynb"}`), started(event.FileWrite, "/w/a.ipynb")},
		{"web fetch keeps the host only", tool("WebFetch", `{"url":"https://u:pw@example.com:8443/a?token=x"}`),
			started(event.Web, "example.com")},
		{"web search", tool("WebSearch", `{"query":"private words"}`), started(event.Web, "")},
		{"mcp", tool("mcp__github__create_issue", `{}`), started(event.MCP, "github/create_issue")},
		{"task", tool("TaskCreate", `{"subject":"x"}`), started(event.Task, "")},
		{"unlisted tool", tool("SubagentHandback", `{"message":"x"}`), started(event.Other, "")},
		{"target of the wrong type", tool("Bash", `{"command":["a"]}`), started(event.Shell, "")},
		{"input not an object", tool("Bash", `"ls"`), started(event.Shell, "")},
		{"tool without a name", `"hook_event_name":"PreToolUse"`, started(event.Other, "")},
		{"failure without exit code", `"hook_event_name":"PostToolUseFailure","tool_name":"Read","error":"secret output"`,
			want{kind: event.ToolFailed, category: event.FileRead}},
		{"interrupted", `"hook_event_name":"PostToolUseFailure","tool_name":"Bash","is_interrupt":true,"error":"Exit code 130"`,
			want{kind: event.ToolFailed, category: event.Shell, err: "interrupted"}},
		{"denied keeps no reason", `"hook_event_name":"PermissionDenied","tool_name":"Bash","reason":"rm is dangerous"`,
			want{kind: event.PermissionDenied, category: event.Shell, data: map[string]any{"hook_event_name": "PermissionDenied"}}},
		{"turn failed", `"hook_event_name":"StopFailure","error":"rate_limit"`,
			want{kind: event.TurnFailed, err: "rate_limit"}},
		{"turn failed with a message", `"hook_event_name":"StopFailure","error":"Request for foo failed"`,
			want{kind: event.TurnFailed}},
		{"pre compact", `"hook_event_name":"PreCompact","trigger":"manual","custom_instructions":"private"`,
			want{kind: event.ContextCompacted, data: map[string]any{"hook_event_name": "PreCompact", "phase": "pre", "trigger": "manual"}}},
		{"post compact", `"hook_event_name":"PostCompact","trigger":"auto"`,
			want{kind: event.ContextCompacted, data: map[string]any{"hook_event_name": "PostCompact", "phase": "post", "trigger": "auto"}}},
		{"field of the wrong type", `"hook_event_name":"Notification","notification_type":"idle_prompt","model":{"id":1}`,
			want{kind: event.Notification, data: map[string]any{"hook_event_name": "Notification", "notification_type": "idle_prompt"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e, err := Normalize([]byte(`{"session_id":"s1",`+tt.fields+`}`), received)
			if err != nil {
				t.Fatal(err)
			}
			checkValid(t, e)
			if e.Kind != tt.want.kind {
				t.Errorf("kind = %s, want %s", e.Kind, tt.want.kind)
			}
			var category event.Category
			var target, failure event.NullString
			if e.Tool != nil {
				category, target = e.Tool.Category, e.Tool.Target
			}
			if e.Outcome != nil {
				failure = e.Outcome.Error
			}
			if category != tt.want.category || target != tt.want.target || failure != tt.want.err {
				t.Errorf("got %q %q %q, want %q %q %q",
					category, target, failure, tt.want.category, tt.want.target, tt.want.err)
			}
			if tt.want.data != nil {
				got, _ := json.Marshal(e.ProviderData)
				wantData, _ := json.Marshal(tt.want.data)
				if !bytes.Equal(got, wantData) {
					t.Errorf("provider_data = %s, want %s", got, wantData)
				}
			}
		})
	}
}

func TestIDs(t *testing.T) {
	normalize := func(fields string, at time.Time) event.Envelope {
		t.Helper()
		e, err := Normalize([]byte(`{"session_id":"s1",`+fields+`}`), at)
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	later := received.Add(time.Second)
	const (
		toolUse  = `"hook_event_name":"PostToolUse","tool_name":"Bash","tool_use_id":"t1"`
		prompt   = `"hook_event_name":"UserPromptSubmit","prompt_id":"p1","prompt":"hi"`
		injected = `"hook_event_name":"UserPromptSubmit","prompt_id":"p1","prompt":"<agent-message from=\"a\">hi"`
		stop     = `"hook_event_name":"Stop","prompt_id":"p1"`
	)
	for _, same := range []string{toolUse, prompt} {
		if normalize(same, received).ID != normalize(same, later).ID {
			t.Errorf("ID depends on the receipt time: %s", same)
		}
	}
	for _, differs := range []string{injected, stop} {
		if normalize(differs, received).ID == normalize(differs, later).ID {
			t.Errorf("ID should depend on the receipt time: %s", differs)
		}
	}
	real, fake := normalize(prompt, received), normalize(injected, received)
	if real.ID == fake.ID || fake.ProviderData["injected"] != true || real.ProviderData["injected"] != nil {
		t.Errorf("injected prompt: %s %v, real %s %v", fake.ID, fake.ProviderData, real.ID, real.ProviderData)
	}
}

func TestNormalizeKeepsOutputOutOfTheEncoding(t *testing.T) {
	e, err := Normalize([]byte(`{"session_id":"s1","hook_event_name":"PostToolUse","tool_name":"Bash",
		"tool_use_id":"t1","duration_ms":-5,"tool_response":{"stdout":"TOPSECRET"}}`), received)
	if err != nil {
		t.Fatal(err)
	}
	data := checkValid(t, e)
	if !bytes.Contains(e.Output, []byte("TOPSECRET")) || bytes.Contains(data, []byte("TOPSECRET")) {
		t.Errorf("Output = %s\nencoded: %s", e.Output, data)
	}
	if e.Outcome.DurationMS != nil {
		t.Error("negative duration kept")
	}
	if !strings.Contains(string(data), `"time": "2026-11-28T10:30:25.412Z"`) {
		t.Errorf("time not truncated to milliseconds: %s", data)
	}
}

func TestNormalizeErrors(t *testing.T) {
	for _, bad := range []string{"", "not json", "[]", `"x"`, "null", "{}", `{"session_id":5}`, `{"session_id":"s"`} {
		if e, err := Normalize([]byte(bad), received); err == nil {
			t.Errorf("%q gave %+v, want an error", bad, e)
		}
	}
}

func FuzzNormalize(f *testing.F) {
	for _, fx := range fixtures(f) {
		f.Add([]byte(fx.Payload))
	}
	f.Add([]byte(`{"session_id":"s","hook_event_name":"PreToolUse","tool_name":"mcp____","tool_input":null}`))
	f.Fuzz(func(t *testing.T, raw []byte) {
		if e, err := Normalize(raw, received); err == nil {
			checkValid(t, e)
		}
	})
}

func TestSalvage(t *testing.T) {
	full := `{"session_id":"s1","hook_event_name":"PostToolUse","tool_name":"Read",` +
		`"tool_input":{"file_path":"/w/a"},"tool_response":{"content":"tool_use_id \"x\" ` +
		strings.Repeat("y", 500) + `","tool_use_id":"decoy"},"tool_use_id":"toolu_real","duration_ms":42}`
	salvaged, err := Salvage([]byte(full[:200]), []byte(full[len(full)-80:]))
	if err != nil {
		t.Fatal(err)
	}
	e, err := Normalize(salvaged, received)
	if err != nil {
		t.Fatal(err)
	}
	whole, err := Normalize([]byte(full), received)
	if err != nil {
		t.Fatal(err)
	}
	if e.ID != whole.ID || e.Kind != event.ToolCompleted || e.Tool.Target != "/w/a" || *e.Outcome.DurationMS != 42 {
		t.Errorf("got %+v %+v from %s", e, e.Tool, salvaged)
	}
	for _, bad := range []string{"", "[1", "garbage"} {
		if _, err := Salvage([]byte(bad), nil); err == nil {
			t.Errorf("salvaged %q", bad)
		}
	}
}

func TestTestedVersionIsTheNewestFixtureVersion(t *testing.T) {
	dirs, err := filepath.Glob("testdata/[0-9]*")
	if err != nil || len(dirs) == 0 {
		t.Fatal(dirs, err)
	}
	// Versions compare numerically part by part.
	parts := func(v string) []int {
		var out []int
		for _, s := range strings.Split(v, ".") {
			n, err := strconv.Atoi(s)
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, n)
		}
		return out
	}
	newest := slices.MaxFunc(dirs, func(a, b string) int {
		return slices.Compare(parts(filepath.Base(a)), parts(filepath.Base(b)))
	})
	if got := filepath.Base(newest); got != TestedVersion {
		t.Errorf("TestedVersion = %s, newest fixtures are %s", TestedVersion, got)
	}
}
