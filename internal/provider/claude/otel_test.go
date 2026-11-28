package claude

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	"google.golang.org/protobuf/encoding/protojson"
)

func samples(t *testing.T, name string) *logspb.LogsData {
	t.Helper()
	raw, err := os.ReadFile("testdata/otel/" + name)
	if err != nil {
		t.Fatal(err)
	}
	data := &logspb.LogsData{}
	if err := protojson.Unmarshal(raw, data); err != nil {
		t.Fatal(err)
	}
	return data
}

func TestParseRecordedLogs(t *testing.T) {
	first, none := ParseLogs(samples(t, "01-logs.json"), received)
	second, decisions := ParseLogs(samples(t, "02-logs.json"), received)
	if len(first) != 1 || len(none) != 0 || len(second) != 1 || len(decisions) != 1 {
		t.Fatalf("got %d %d %d %d", len(first), len(none), len(second), len(decisions))
	}
	r := second[0]
	if r.Model != "claude-sonnet-5-5" || r.OutputTokens != 570 || r.CacheReadTokens != 21832 ||
		r.CacheWriteTokens != 14556 || r.CacheWrite1hTokens != 14556 || r.InputTokens != 2 ||
		r.QuerySource != "repl_main_thread" || r.DurationMS != 4732 || r.RequestID == "" || r.PromptID == "" ||
		*r.ReportedCostUSD < 0.066 || *r.ReportedCostUSD > 0.067 ||
		!strings.HasPrefix(r.SessionID, "claude_code:") || r.Time.Year() != 2026 {
		t.Errorf("request = %+v", r)
	}

	d := decisions[0]
	checkValid(t, d)
	if d.Tool.Name != "Bash" || d.ProviderData["decision"] != "accept" || d.ProviderData["decision_source"] != "config" ||
		d.Correlation.ToolUseID == "" || d.Provider.Version != "2.1.332" {
		t.Errorf("decision = %+v %v", d, d.ProviderData)
	}
	// Nothing that identifies the account survives.
	encoded, err := json.Marshal([]any{first, second, decisions})
	if err != nil {
		t.Fatal(err)
	}
	for _, leak := range []string{"user@example.com", "user_0000", strings.Repeat("0", 40)} {
		if strings.Contains(string(encoded), leak) {
			t.Errorf("%q was kept: %s", leak, encoded)
		}
	}
}

func TestParseLogsOddValues(t *testing.T) {
	str := func(v string) *commonpb.AnyValue {
		return &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: v}}
	}
	record := func(pairs ...string) *logspb.LogsData {
		var kvs []*commonpb.KeyValue
		for i := 0; i < len(pairs); i += 2 {
			kvs = append(kvs, &commonpb.KeyValue{Key: pairs[i], Value: str(pairs[i+1])})
		}
		return &logspb.LogsData{ResourceLogs: []*logspb.ResourceLogs{{ScopeLogs: []*logspb.ScopeLogs{
			{LogRecords: []*logspb.LogRecord{{Attributes: kvs}}}}}}}
	}
	got, _ := ParseLogs(record("event.name", "api_request", "session.id", "s", "request_id", "r",
		"input_tokens", "12", "output_tokens", "-5", "cache_read_tokens", "NaN", "cache_creation_tokens", "x"), received)
	if len(got) != 1 || got[0].InputTokens != 12 || got[0].OutputTokens != 0 || got[0].CacheReadTokens != 0 ||
		got[0].CacheWriteTokens != 0 || got[0].ReportedCostUSD != nil || !got[0].Time.Equal(received.Truncate(1e6)) {
		t.Errorf("got %+v", got)
	}
	for name, data := range map[string]*logspb.LogsData{
		"no request id": record("event.name", "api_request", "session.id", "s"),
		"no session":    record("event.name", "api_request", "request_id", "r"),
		"no tool use":   record("event.name", "tool_decision", "session.id", "s", "decision", "reject"),
		"other event":   record("event.name", "user_prompt", "session.id", "s"),
		"nil":           nil,
	} {
		requests, decisions := ParseLogs(data, received)
		if len(requests)+len(decisions) != 0 {
			t.Errorf("%s: %v %v", name, requests, decisions)
		}
	}
}
