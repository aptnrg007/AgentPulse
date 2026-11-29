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

	"github.com/aptnrg007/AgentPulse/internal/provider/codex"
	"github.com/aptnrg007/AgentPulse/internal/store"
)

// A recorded Codex session through the whole hook: nothing printed, usage
// stored once with cached input apart, and no planted secret on disk.
func TestCodexSession(t *testing.T) {
	home := newHome(t, "[hook]\ndeadline_ms = 5000\n")
	files, err := filepath.Glob(filepath.Join("..", "provider", "codex", "testdata", "0.172.0", "*", "*.json"))
	if err != nil || len(files) == 0 {
		t.Fatal(files, err)
	}
	type recorded struct {
		ReceivedAt string          `json:"received_at"`
		Payload    json.RawMessage `json:"payload"`
	}
	var session []recorded
	for _, path := range files {
		if strings.HasSuffix(path, ".golden.json") {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var f recorded
		if err := json.Unmarshal(data, &f); err != nil {
			t.Fatal(err)
		}
		session = append(session, f)
	}
	slices.SortFunc(session, func(a, b recorded) int { return strings.Compare(a.ReceivedAt, b.ReceivedAt) })
	for _, r := range session {
		// A tool or model event delivered twice must not count twice.
		times := 1
		if strings.Contains(string(r.Payload), `"tool_use_id"`) || strings.Contains(string(r.Payload), `"request_id"`) {
			times = 2
		}
		for range times {
			var out strings.Builder
			Run(context.Background(), codex.Adapter{}, strings.NewReader(string(r.Payload)), &out)
			if out.Len() != 0 {
				t.Fatalf("stdout = %q", out.String())
			}
		}
	}

	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(home, store.DBFile))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.ListAPIRequests(ctx, time.Time{}, "")
	if err != nil || len(rows) != 2 {
		t.Fatalf("requests: %+v %v", rows, err)
	}
	var input, cached, output int64
	for _, r := range rows {
		if r.Provider() != "codex" || r.Source != "hook" || r.Model != "gpt-6-luna" || r.ReportedCostUSD != nil {
			t.Errorf("request = %+v", r)
		}
		input, cached, output = input+r.InputTokens, cached+r.CacheReadTokens, output+r.OutputTokens
	}
	// The session reported 14417+14585 input, of which 11136+14208 cached.
	if input != 3658 || cached != 25344 || output != 166 {
		t.Errorf("input %d cached %d output %d", input, cached, output)
	}
	got, err := db.GetSession(ctx, "codex:", store.SessionFilter{})
	if err != nil || got.Provider != "codex" || got.Model != "gpt-6-luna" || got.PromptCount != 1 ||
		got.ToolCount != 1 || got.ErrorCount != 0 || got.Status != "ended" {
		t.Errorf("session = %+v %v", got, err)
	}
	all, err := filepath.Glob(filepath.Join(home, "*"))
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range all {
		data, err := os.ReadFile(path)
		if err == nil && (strings.Contains(string(data), "AKIAIOSFODNN7EXAMPLE") || strings.Contains(string(data), "FAKE00000000")) {
			t.Errorf("a secret is in %s", path)
		}
	}
}
