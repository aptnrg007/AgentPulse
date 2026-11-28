package store

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aptnrg007/AgentPulse/internal/event"
)

func tool(name, target string, findings ...event.Finding) func(*event.Envelope) {
	return func(e *event.Envelope) {
		e.Tool = &event.Tool{Name: name, Category: event.Shell, Target: event.NullString(target)}
		e.Findings = findings
	}
}

func TestSearch(t *testing.T) {
	ctx := context.Background()
	s := openStore(t, t.TempDir())
	f := found("f1", "high")
	f.Evidence = "needle in the evidence only"
	ingest(t, s,
		ev("a", event.ToolStarted, 1, data("cwd", "/w/alpha"), tool("Bash", "git push --force origin main", f)),
		ev("a", event.ToolCompleted, 2, tool("Read", `/w/alpha/.ENV "quoted"`)),
		ev("b", event.ToolStarted, 3, data("cwd", "/w/beta"), tool("Bash", "rm x")),
		ev("b", event.PromptSubmitted, 4),
	)
	// Evidence added later, as by a rescan, is searchable too.
	later := ev("b", event.ToolStarted, 3, tool("Bash", "rm x"))
	g := found("g1", "low")
	g.Evidence = "rescanned haystack"
	if _, err := s.AddFindings(ctx, later, []event.Finding{g}); err != nil {
		t.Fatal(err)
	}

	search := func(f SearchFilter) string {
		t.Helper()
		got, err := s.Search(ctx, f)
		if err != nil {
			t.Fatalf("%+v: %v", f, err)
		}
		var out []string
		for _, m := range got {
			out = append(out, strings.TrimPrefix(m.Event.SessionID, "claude_code:")+m.Event.Time.Format("05")+strings.Join(m.Severities, "+"))
		}
		return strings.Join(out, " ")
	}
	for name, tt := range map[string]struct {
		filter SearchFilter
		want   string
	}{
		"all":                {SearchFilter{}, "b04 b03low a02 a01high"},
		"substring":          {SearchFilter{Text: "ush --for"}, "a01high"},
		"case":               {SearchFilter{Text: ".env"}, "a02"},
		"quotes are literal": {SearchFilter{Text: `"quoted"`}, "a02"},
		"not a query":        {SearchFilter{Text: "push OR rm"}, ""},
		"syntax characters":  {SearchFilter{Text: `*) AND ("`}, ""},
		"short":              {SearchFilter{Text: "rm"}, "b03low"},
		"short evidence":     {SearchFilter{Text: "ys"}, "b03low"},
		"evidence":           {SearchFilter{Text: "needle"}, "a01high"},
		"rescanned":          {SearchFilter{Text: "haystack"}, "b03low"},
		"kind":               {SearchFilter{Kind: event.ToolCompleted}, "a02"},
		"tool":               {SearchFilter{Tool: "Bash"}, "b03low a01high"},
		"severity":           {SearchFilter{Severity: "high"}, "a01high"},
		"project name":       {SearchFilter{Project: "beta"}, "b04 b03low"},
		"project path":       {SearchFilter{Project: "/w/alpha"}, "a02 a01high"},
		"session":            {SearchFilter{SessionID: "claude_code:a", Tool: "Bash"}, "a01high"},
		"since":              {SearchFilter{Since: base.Add(3 * time.Second)}, "b04 b03low"},
		"limit":              {SearchFilter{Limit: 1}, "b04"},
	} {
		if got := search(tt.filter); got != tt.want {
			t.Errorf("%s: %q, want %q", name, got, tt.want)
		}
	}

	options, err := s.SearchOptions(ctx)
	if err != nil || !slices.Equal(options.Tools, []string{"Bash", "Read"}) || !slices.Equal(options.Projects, []string{"alpha", "beta"}) {
		t.Errorf("%+v %v", options, err)
	}

	// Deleting a session takes it out of the index.
	if _, err := s.db.Exec("DELETE FROM sessions WHERE id = 'claude_code:a'"); err != nil {
		t.Fatal(err)
	}
	if n := count(t, s, "search_index"); n != 2 {
		t.Errorf("%d index rows left, want 2", n)
	}
}

func TestSearchIndexesWhatWasStoredBefore(t *testing.T) {
	home := t.TempDir()
	s := openStore(t, home)
	ingest(t, s, ev("a", event.ToolStarted, 1, tool("Bash", "terraform destroy", found("f", "high"))))
	for _, q := range []string{"DROP TRIGGER search_event_added", "DROP TRIGGER search_finding_added",
		"DROP TRIGGER search_event_removed", "DROP TRIGGER search_finding_removed", "DROP TABLE search_index",
		"PRAGMA user_version = 4"} {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	got, err := openStore(t, home).Search(context.Background(), SearchFilter{Text: "terraform"})
	if err != nil || len(got) != 1 {
		t.Errorf("%v %v", got, err)
	}
}
