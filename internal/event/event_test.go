package event_test

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aptnrg007/AgentPulse/internal/event"
	"github.com/aptnrg007/AgentPulse/internal/event/eventtest"
)

var at = time.Date(2026, 11, 28, 10, 30, 25, 412e6, time.UTC)

// full has every field set.
func full() event.Envelope {
	duration := int64(2840)
	return event.Envelope{
		Spec:      event.Spec,
		ID:        event.DerivedID("claude_code", "s1", event.ToolFailed, "toolu_1"),
		Time:      at,
		Provider:  event.Provider{Name: "claude_code", Version: "2.1.332"},
		SessionID: "claude_code:s1",
		Project:   &event.Project{ID: event.ProjectID("/work/app"), Root: "/work/app"},
		Kind:      event.ToolFailed,
		Correlation: event.Correlation{
			PromptID: "p1", ToolUseID: "toolu_1", AgentID: "a1", AgentType: "Explore",
		},
		Tool:    &event.Tool{Name: "mcp__db__query", Category: event.MCP, Target: "db/query", MCPServer: "db"},
		Outcome: &event.Outcome{Status: event.Failed, DurationMS: &duration, Error: "exit code 1"},
		Privacy: event.Privacy{
			ContentCaptured: true, Redactions: 1,
			DetectorHits: []event.DetectorHit{{Rule: "secret.aws_access_key", Count: 1}},
		},
		Content:      &event.Content{Prompt: "hi", ToolInput: json.RawMessage(`{"a":1}`)},
		ProviderData: map[string]any{"hook_event_name": "PostToolUseFailure"},
	}
}

// bare has only what every envelope must have.
func bare() event.Envelope {
	return event.Envelope{
		Spec:      event.Spec,
		ID:        event.TimeID(at, []byte("x")),
		Time:      at,
		Provider:  event.Provider{Name: "claude_code"},
		SessionID: "claude_code:s1",
		Kind:      event.SessionEnded,
	}
}

func TestRoundTripAndSchema(t *testing.T) {
	for name, want := range map[string]event.Envelope{"full": full(), "bare": bare()} {
		t.Run(name, func(t *testing.T) {
			if err := want.Validate(); err != nil {
				t.Fatal(err)
			}
			data, err := json.Marshal(want)
			if err != nil {
				t.Fatal(err)
			}
			if err := eventtest.Validate(data); err != nil {
				t.Fatalf("%v\n%s", err, data)
			}
			var got event.Envelope
			if err := json.Unmarshal(data, &got); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("round trip changed the envelope:\n got %+v\nwant %+v", got, want)
			}
		})
	}
}

func TestEmptyStringsEncodeAsNull(t *testing.T) {
	data, err := json.Marshal(bare())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"version":null`, `"agent_id":null`, `"tool":null`, `"time":"2026-11-28T10:30:25.412Z"`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("missing %s in %s", want, data)
		}
	}
}

func TestInvalid(t *testing.T) {
	negative := int64(-1)
	tests := []struct {
		name   string
		change func(*event.Envelope)
		// schema is false for rules that JSON Schema cannot express here.
		schema bool
	}{
		{"spec", func(e *event.Envelope) { e.Spec = "v1" }, true},
		{"id", func(e *event.Envelope) { e.ID = "evt_short" }, true},
		{"zero time", func(e *event.Envelope) { e.Time = time.Time{} }, false},
		{"local time", func(e *event.Envelope) { e.Time = at.In(time.FixedZone("x", 3600)) }, true},
		{"session id", func(e *event.Envelope) { e.SessionID = "s1" }, true},
		{"session of another provider", func(e *event.Envelope) { e.SessionID = "other:s1" }, false},
		{"kind", func(e *event.Envelope) { e.Kind = "tool.exploded" }, true},
		{"tool kind without tool", func(e *event.Envelope) { e.Tool = nil }, false},
		{"tool name", func(e *event.Envelope) { e.Tool.Name = "" }, true},
		{"category", func(e *event.Envelope) { e.Tool.Category = "magic" }, true},
		{"status", func(e *event.Envelope) { e.Outcome.Status = "meh" }, true},
		{"duration", func(e *event.Envelope) { e.Outcome.DurationMS = &negative }, true},
		{"project id", func(e *event.Envelope) { e.Project.Root = "/other" }, false},
		{"relative root", func(e *event.Envelope) { e.Project = &event.Project{ID: event.ProjectID("x"), Root: "x"} }, true},
		{"empty hit", func(e *event.Envelope) { e.Privacy.DetectorHits[0].Count = 0 }, true},
		{"uncaptured content", func(e *event.Envelope) { e.Privacy.ContentCaptured = false }, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := full()
			tt.change(&e)
			if err := e.Validate(); err == nil {
				t.Error("Validate accepted it")
			}
			data, err := json.Marshal(e)
			if err != nil {
				t.Fatal(err)
			}
			if err := eventtest.Validate(data); tt.schema && err == nil {
				t.Errorf("schema accepted %s", data)
			}
		})
	}
}

func TestSchemaRejectsUnknownProperty(t *testing.T) {
	data, err := json.Marshal(bare())
	if err != nil {
		t.Fatal(err)
	}
	data = append([]byte(`{"prompt":"leak",`), data[1:]...)
	if err := eventtest.Validate(data); err == nil {
		t.Error("schema accepted an unknown property")
	}
}

func TestSchemaEnumsMatchGo(t *testing.T) {
	var s struct {
		Properties struct {
			Kind struct{ Enum []event.Kind }
			Tool struct {
				Properties struct {
					Category struct{ Enum []event.Category }
				}
			}
		}
	}
	if err := json.Unmarshal(event.Schema, &s); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(s.Properties.Kind.Enum, event.Kinds) {
		t.Errorf("schema kinds %v != %v", s.Properties.Kind.Enum, event.Kinds)
	}
	if got := s.Properties.Tool.Properties.Category.Enum; !slices.Equal(got, event.Categories) {
		t.Errorf("schema categories %v != %v", got, event.Categories)
	}
}

func TestIDs(t *testing.T) {
	id := event.DerivedID("claude_code", "s", event.ToolStarted, "k")
	// A fixed value: changing the derivation would duplicate replayed events.
	// sha256("claude_code|s|tool.started|k"), base32, first 26 characters.
	if want := "evt_bkzagy732zlmbqzdc43ep2froz"; id != want {
		t.Errorf("id = %q, want %q", id, want)
	}
	if got, want := event.ProjectID("/work/app"), "prj_obdh57zobirwjf7q"; got != want {
		t.Errorf("project id = %q, want %q", got, want)
	}
	if id != event.DerivedID("claude_code", "s", event.ToolStarted, "k") {
		t.Error("DerivedID is not deterministic")
	}
	for _, other := range []string{
		event.DerivedID("claude_code", "s2", event.ToolStarted, "k"),
		event.DerivedID("claude_code", "s", event.ToolCompleted, "k"),
		event.DerivedID("claude_code", "s", event.ToolStarted, "k2"),
	} {
		if other == id {
			t.Errorf("collision on %q", id)
		}
	}

	a, b := event.TimeID(at, []byte("a")), event.TimeID(at, []byte("b"))
	if a == b || a != event.TimeID(at, []byte("a")) {
		t.Errorf("TimeID: %q, %q", a, b)
	}
	if later := event.TimeID(at.Add(time.Millisecond), []byte("a")); later <= a || later <= b {
		t.Errorf("TimeID does not sort by time: %q then %q", a, later)
	}
}
