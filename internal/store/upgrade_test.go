package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/aptnrg007/AgentPulse/internal/event"
	"github.com/aptnrg007/AgentPulse/internal/usage"
)

// A database and a spool as v0.1.0 left them must come through unchanged.
func TestUpgradeFromV010(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	all, err := loadMigrations()
	if err != nil {
		t.Fatal(err)
	}
	old := openRaw(t, filepath.Join(home, DBFile))
	for _, m := range all[:6] {
		if _, err := old.Exec(m.sql); err != nil {
			t.Fatalf("%d: %v", m.version, err)
		}
	}
	for _, q := range []string{
		"PRAGMA user_version = 6",
		`INSERT INTO sessions (id, provider, last_event_at, model) VALUES
			('claude_code:a', 'claude_code', 1, 'claude-opus-5-5')`,
		`INSERT INTO api_requests (request_id, session_id, ts, model, query_source, input_tokens, output_tokens,
			cache_read_tokens, cache_write_tokens, cache_write_5m_tokens, cache_write_1h_tokens,
			reported_cost_usd, duration_ms, ingested_at)
			VALUES ('req_1', 'claude_code:a', 5, 'claude-opus-5-5', 'sdk', 1, 2, 3, 4, 5, 6, 0.5, 7, 8)`,
	} {
		if _, err := old.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	spooled := ev("a", event.TurnCompleted, 1)
	spooled.Spec = event.SpecV0
	if err := AppendSpool(home, spooled); err != nil {
		t.Fatal(err)
	}

	s := openStore(t, home)
	if r, err := s.ReplaySpool(ctx, home, 0); err != nil || r.Ingested != 1 || r.Rejected != 0 {
		t.Fatalf("replay: %+v %v", r, err)
	}
	rows, err := s.ListAPIRequests(ctx, time.Time{}, "")
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows: %+v %v", rows, err)
	}
	got := rows[0]
	if got.RequestID != "req_1" || got.Provider() != "claude_code" || got.Source != "otel" ||
		got.InputTokens != 1 || got.OutputTokens != 2 || got.CacheReadTokens != 3 || got.CacheWriteTokens != 4 ||
		got.CacheWrite5mTokens != 5 || got.CacheWrite1hTokens != 6 || got.DurationMS != 7 ||
		got.ReasoningTokens != nil || got.ReportedCostUSD == nil || *got.ReportedCostUSD != 0.5 {
		t.Errorf("request = %+v", got)
	}
	session, err := s.GetSession(ctx, "claude_code:a", SessionFilter{})
	if err != nil || session.Model != "claude-opus-5-5" {
		t.Errorf("session = %+v %v", session, err)
	}

	// The same request ID from another agent is another request.
	reasoning := int64(9)
	again := []usage.APIRequest{
		{RequestID: "req_1", SessionID: "claude_code:a", Model: "m", Time: time.UnixMilli(9)},
		{RequestID: "req_1", SessionID: "codex:b", Model: "gpt-6-luna", Time: time.UnixMilli(10),
			Source: "hook", ReasoningTokens: &reasoning},
	}
	if err := s.IngestAPIRequests(ctx, again); err != nil {
		t.Fatal(err)
	}
	rows, err = s.ListAPIRequests(ctx, time.Time{}, "")
	if err != nil || len(rows) != 2 || rows[0].Model != "claude-opus-5-5" || rows[1].Source != "hook" ||
		rows[1].ReasoningTokens == nil || *rows[1].ReasoningTokens != 9 {
		t.Errorf("rows: %+v %v", rows, err)
	}
}
