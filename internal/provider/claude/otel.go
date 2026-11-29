package claude

import (
	"math"
	"strconv"
	"time"

	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"

	"github.com/aptnrg007/AgentPulse/internal/event"
	"github.com/aptnrg007/AgentPulse/internal/usage"
)

// ParseLogs picks the model requests and tool decisions out of Claude Code's
// telemetry. Everything else is ignored.
//
// Telemetry records identify the account (email, user and organization IDs).
// Only the fields read here are kept.
func ParseLogs(data *logspb.LogsData, receivedAt time.Time) (requests []usage.APIRequest, decisions []event.Envelope) {
	for _, rl := range data.GetResourceLogs() {
		version := attributes(rl.GetResource().GetAttributes()).text("service.version")
		for _, sl := range rl.GetScopeLogs() {
			for _, record := range sl.GetLogRecords() {
				a := attributes(record.GetAttributes())
				session := a.text("session.id")
				if session == "" {
					continue
				}
				at := recordTime(a, record, receivedAt)
				// The name is an attribute; the record's own event_name is empty.
				switch a.text("event.name") {
				case "api_request":
					if r, ok := apiRequest(a, session, at); ok {
						requests = append(requests, r)
					}
				case "tool_decision":
					if e, ok := toolDecision(a, session, version, at); ok {
						decisions = append(decisions, e)
					}
				}
			}
		}
	}
	return requests, decisions
}

type attributeMap map[string]*commonpb.AnyValue

func attributes(kvs []*commonpb.KeyValue) attributeMap {
	m := make(attributeMap, len(kvs))
	for _, kv := range kvs {
		m[kv.GetKey()] = kv.GetValue()
	}
	return m
}

func (a attributeMap) text(key string) string { return a[key].GetStringValue() }

// number reads a value that may be an integer, a double or a string of either:
// Claude Code is not consistent.
func (a attributeMap) number(key string) (float64, bool) {
	var f float64
	switch v := a[key].GetValue().(type) {
	case *commonpb.AnyValue_IntValue:
		f = float64(v.IntValue)
	case *commonpb.AnyValue_DoubleValue:
		f = v.DoubleValue
	case *commonpb.AnyValue_StringValue:
		parsed, err := strconv.ParseFloat(v.StringValue, 64)
		if err != nil {
			return 0, false
		}
		f = parsed
	default:
		return 0, false
	}
	if math.IsNaN(f) || math.IsInf(f, 0) || f < 0 || f > 1<<53 {
		return 0, false
	}
	return f, true
}

func (a attributeMap) count(key string) int64 {
	f, _ := a.number(key)
	return int64(f)
}

func recordTime(a attributeMap, record *logspb.LogRecord, fallback time.Time) time.Time {
	if t, err := time.Parse(time.RFC3339Nano, a.text("event.timestamp")); err == nil {
		return t.UTC().Truncate(time.Millisecond)
	}
	if n := record.GetTimeUnixNano(); n > 0 && n <= math.MaxInt64 {
		return time.Unix(0, int64(n)).UTC().Truncate(time.Millisecond)
	}
	return fallback.UTC().Truncate(time.Millisecond)
}

func apiRequest(a attributeMap, session string, at time.Time) (usage.APIRequest, bool) {
	r := usage.APIRequest{
		RequestID:          a.text("request_id"),
		SessionID:          Provider + ":" + session,
		Time:               at,
		PromptID:           a.text("prompt.id"),
		AgentID:            a.text("agent_id"),
		Model:              a.text("model"),
		QuerySource:        a.text("query_source"),
		Speed:              a.text("speed"),
		InputTokens:        a.count("input_tokens"),
		OutputTokens:       a.count("output_tokens"),
		CacheReadTokens:    a.count("cache_read_tokens"),
		CacheWriteTokens:   a.count("cache_creation_tokens"),
		CacheWrite5mTokens: a.count("cache_creation_5m_tokens"),
		CacheWrite1hTokens: a.count("cache_creation_1h_tokens"),
		DurationMS:         a.count("duration_ms"),
	}
	if cost, ok := a.number("cost_usd"); ok {
		r.ReportedCostUSD = &cost
	}
	// The request ID is the key that makes a repeated export harmless.
	return r, r.RequestID != ""
}

func toolDecision(a attributeMap, session, version string, at time.Time) (event.Envelope, bool) {
	toolUseID, name, decision := a.text("tool_use_id"), a.text("tool_name"), a.text("decision")
	if toolUseID == "" || decision == "" {
		return event.Envelope{}, false
	}
	data := map[string]any{"decision": decision}
	for key, from := range map[string]string{"decision_source": "source", "permission_mode": "permission_mode"} {
		if v := a.text(from); v != "" {
			data[key] = v
		}
	}
	return event.Envelope{
		Spec:      event.Spec,
		ID:        event.DerivedID(Provider, session, event.PermissionDecided, toolUseID),
		Time:      at,
		Provider:  event.Provider{Name: Provider, Version: event.NullString(version)},
		SessionID: Provider + ":" + session,
		Kind:      event.PermissionDecided,
		EventName: "tool_decision",
		Correlation: event.Correlation{
			PromptID:  event.NullString(a.text("prompt.id")),
			ToolUseID: event.NullString(toolUseID),
			AgentID:   event.NullString(a.text("agent_id")),
		},
		Tool:         tool(payload{ToolName: name}),
		Privacy:      event.Privacy{DetectorHits: []event.DetectorHit{}},
		ProviderData: data,
	}, true
}
