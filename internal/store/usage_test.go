package store

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/aptnrg007/AgentPulse/internal/event"
	"github.com/aptnrg007/AgentPulse/internal/usage"
)

func TestAPIRequestsAndCoverage(t *testing.T) {
	ctx := context.Background()
	s := openStore(t, t.TempDir())
	ingest(t, s,
		ev("with", event.SessionStarted, 0, data("cwd", "/w/app")),
		ev("without", event.SessionStarted, 100),
	)
	cost := 0.25
	full := usage.APIRequest{
		RequestID: "r1", SessionID: "claude_code:with", Time: base.Add(time.Second), PromptID: "p", AgentID: "a",
		Model: "m", QuerySource: "repl_main_thread", Speed: "normal", InputTokens: 1, OutputTokens: 2,
		CacheReadTokens: 3, CacheWriteTokens: 9, CacheWrite5mTokens: 4, CacheWrite1hTokens: 5,
		ReportedCostUSD: &cost, DurationMS: 6,
	}
	bare := usage.APIRequest{RequestID: "r2", SessionID: "claude_code:telemetry-only", Time: base.Add(2 * time.Second), Model: "m"}
	for range 2 { // exports are retried
		if err := s.IngestAPIRequests(ctx, []usage.APIRequest{full, bare}); err != nil {
			t.Fatal(err)
		}
	}

	// Unsaid, a request came from telemetry.
	full.Source, bare.Source = "otel", "otel"
	rows, err := s.ListAPIRequests(ctx, time.Time{}, "")
	if err != nil || len(rows) != 2 {
		t.Fatalf("%v %v", rows, err)
	}
	if !reflect.DeepEqual(rows[0].APIRequest, full) || rows[0].Project != "app" || rows[0].ProjectID == "" {
		t.Errorf("row = %+v", rows[0])
	}
	if !reflect.DeepEqual(rows[1].APIRequest, bare) || rows[1].Project != "" {
		t.Errorf("row = %+v", rows[1])
	}
	if one, err := s.ListAPIRequests(ctx, time.Time{}, "claude_code:with"); err != nil || len(one) != 1 {
		t.Errorf("by session: %v %v", one, err)
	}
	if later, err := s.ListAPIRequests(ctx, base.Add(2*time.Second), ""); err != nil || len(later) != 1 {
		t.Errorf("since: %v %v", later, err)
	}

	// A session with no model from hooks takes the main thread's, not that of a
	// background request.
	request := func(id, source, model string, at int) usage.APIRequest {
		return usage.APIRequest{RequestID: id, SessionID: "claude_code:without", Time: base.Add(time.Duration(at) * time.Second),
			QuerySource: source, Model: model}
	}
	if got := session(t, s, "without").Model; got != "" {
		t.Errorf("model = %q before any telemetry", got)
	}
	if err := s.IngestAPIRequests(ctx, []usage.APIRequest{request("m1", "sdk", "old", 101),
		request("m2", "repl_main_thread", "main", 102), request("m3", "prompt_suggestion", "background", 103),
		request("m4", "agent:builtin:Explore", "sub", 104)}); err != nil {
		t.Fatal(err)
	}
	if got := session(t, s, "without").Model; got != "main" {
		t.Errorf("model = %q, want the main thread's", got)
	}
	ingest(t, s, ev("without", event.SessionStarted, 105, data("model", "from-hooks")))
	if got := session(t, s, "without").Model; got != "from-hooks" {
		t.Errorf("model = %q, want the hooks'", got)
	}
	if _, err := s.db.Exec("DELETE FROM api_requests WHERE request_id LIKE 'm%'"); err != nil {
		t.Fatal(err)
	}

	for since, want := range map[time.Time]usage.Coverage{
		{}:                           {SessionsWithUsage: 2, SessionsWithoutUsage: 1},
		base.Add(50 * time.Second):   {SessionsWithoutUsage: 1},
		base.Add(1000 * time.Second): {},
	} {
		if got, err := s.Coverage(ctx, since, ""); err != nil || got != want {
			t.Errorf("since %v: %+v %v, want %+v", since, got, err, want)
		}
	}
}
