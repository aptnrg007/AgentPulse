package store

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/aptnrg007/AgentPulse/internal/event"
	"github.com/aptnrg007/AgentPulse/internal/usage"
)

// populate stores a session that has something in every table.
func populate(t *testing.T, s *Store, name, marker string, day int) {
	t.Helper()
	f := found("f-"+name, "high")
	f.Evidence = "evidence " + marker
	ingest(t, s,
		ev(name, event.SessionStarted, day*86400, data("cwd", "/w/"+name)),
		ev(name, event.ToolStarted, day*86400+1, tool("Bash", "run "+marker, f)),
	)
	if err := s.IngestAPIRequests(context.Background(), []usage.APIRequest{{
		RequestID: "r-" + name, SessionID: "claude_code:" + name, Time: base.Add(time.Duration(day) * 24 * time.Hour), Model: "m",
	}}); err != nil {
		t.Fatal(err)
	}
}

func sizes(t *testing.T, s *Store) [7]int {
	t.Helper()
	var out [7]int
	for i, table := range []string{"sessions", "events", "findings", "api_requests", "projects", "search_index", "search_map"} {
		out[i] = count(t, s, table)
	}
	return out
}

// onDisk reports whether the text is in any of the database's files.
func onDisk(t *testing.T, home, text string) bool {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(home, DBFile+"*"))
	if err != nil || len(files) == 0 {
		t.Fatal(files, err)
	}
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(data, []byte(text)) {
			return true
		}
	}
	return false
}

func TestDeleteSession(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	s := openStore(t, home)
	// Long and unrepeated, so that no index shares or splits it.
	const gone, kept = "zq7marker-of-the-deleted-session-kx9", "zq7marker-of-the-kept-session-pv3"
	populate(t, s, "a", gone, 0)
	populate(t, s, "b", kept, 1)
	if !onDisk(t, home, gone) {
		t.Fatal("the marker is not on disk to begin with")
	}

	d, err := s.DeleteSession(ctx, "claude_code:a")
	if err != nil || d != (Deleted{Sessions: 1, Events: 2, Findings: 1, APIRequests: 1}) {
		t.Fatalf("%+v %v", d, err)
	}
	if got := sizes(t, s); got != [7]int{1, 2, 1, 1, 1, 2, 2} {
		t.Errorf("sizes = %v", got)
	}
	if err := s.Vacuum(ctx); err != nil {
		t.Fatal(err)
	}
	if onDisk(t, home, gone) {
		t.Error("deleted text is still in the database files")
	}
	if !onDisk(t, home, kept) {
		t.Error("kept text is gone")
	}
	if got, err := s.Search(ctx, SearchFilter{Text: "kept-session"}); err != nil || len(got) != 1 {
		t.Errorf("search after vacuum: %d %v", len(got), err)
	}

	if _, err := s.Clear(ctx); err != nil {
		t.Fatal(err)
	}
	if got := sizes(t, s); got != [7]int{} {
		t.Errorf("after clear: %v", got)
	}
	if err := s.Vacuum(ctx); err != nil {
		t.Fatal(err)
	}
	if onDisk(t, home, kept) {
		t.Error("cleared text is still in the database files")
	}
}

func TestSequenceSurvivesDeletionAndVacuum(t *testing.T) {
	ctx := context.Background()
	s := openStore(t, t.TempDir())
	ingest(t, s, ev("a", event.SessionStarted, 0), ev("b", event.SessionStarted, 1), ev("c", event.SessionStarted, 2))
	if _, err := s.DeleteSession(ctx, "claude_code:a"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeleteSession(ctx, "claude_code:c"); err != nil {
		t.Fatal(err)
	}
	if err := s.Vacuum(ctx); err != nil {
		t.Fatal(err)
	}
	ingest(t, s, ev("d", event.SessionStarted, 3))
	got, err := s.EventsAfter(ctx, 0, 10)
	if err != nil || len(got) != 2 || got[0].Seq != 2 || got[1].Seq != 4 {
		t.Errorf("%+v %v; want sequences 2 and 4", got, err)
	}
}

func TestPrune(t *testing.T) {
	ctx := context.Background()
	s := openStore(t, t.TempDir())
	for day, name := range []string{"old", "older-resumed", "new"} {
		populate(t, s, name, name, day*10)
	}
	ingest(t, s, ev("older-resumed", event.Notification, 40*86400))
	if err := s.IngestAPIRequests(ctx, []usage.APIRequest{
		{RequestID: "orphan-old", SessionID: "claude_code:nobody", Time: base, Model: "m"},
		{RequestID: "orphan-new", SessionID: "claude_code:nobody", Time: base.Add(30 * 24 * time.Hour), Model: "m"},
	}); err != nil {
		t.Fatal(err)
	}
	now := base.Add(100 * 24 * time.Hour)
	cutoff := base.Add(15 * 24 * time.Hour)

	// A deadline that has passed deletes nothing and does not count as pruned.
	done, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := s.PruneIfDue(done, now, cutoff); err == nil {
		t.Fatal("pruned with a cancelled context")
	}

	d, err := s.PruneIfDue(ctx, now, cutoff)
	if err != nil || d != (Deleted{Sessions: 1, Events: 2, Findings: 1, APIRequests: 2}) {
		t.Fatalf("%+v %v", d, err)
	}
	if got := sizes(t, s); got[0] != 2 || got[3] != 3 || got[4] != 2 {
		t.Errorf("sizes = %v", got)
	}
	// Not again within a day, even with more to delete.
	for _, again := range []time.Time{now.Add(time.Hour), now.Add(23 * time.Hour)} {
		if d, err := s.PruneIfDue(ctx, again, now); err != nil || d != (Deleted{}) {
			t.Errorf("at %v: %+v %v", again, d, err)
		}
	}
	// A day later, and also if the clock went back.
	if d, err := s.PruneIfDue(ctx, now.Add(25*time.Hour), base.Add(35*24*time.Hour)); err != nil || d.Sessions != 1 {
		t.Errorf("next day: %+v %v", d, err)
	}
	if d, err := s.PruneIfDue(ctx, base, now); err != nil || d.Sessions != 1 {
		t.Errorf("clock set back: %+v %v", d, err)
	}
}

func TestUpgradeKeepsEventsAndSearch(t *testing.T) {
	// A database as version 5 left it, built by running only those migrations.
	home := t.TempDir()
	path := filepath.Join(home, DBFile)
	all, err := loadMigrations()
	if err != nil {
		t.Fatal(err)
	}
	old := openRaw(t, path)
	for _, m := range all[:5] {
		if _, err := old.Exec(m.sql); err != nil {
			t.Fatalf("%d: %v", m.version, err)
		}
	}
	for _, q := range []string{
		"PRAGMA user_version = 5",
		"INSERT INTO sessions (id, provider, last_event_at) VALUES ('claude_code:a', 'claude_code', 1)",
		`INSERT INTO events (id, session_id, ts, kind, target, body, ingested_at) VALUES
			('e2', 'claude_code:a', 2, 'tool.started', 'second target', '{}', 1), ('e1', 'claude_code:a', 1, 'tool.started', 'first target', '{}', 1)`,
		`INSERT INTO findings (id, session_id, event_id, ts, rule_id, category, severity, source, evidence, created_at)
			VALUES ('f', 'claude_code:a', 'e1', 1, 'r', 'secret', 'high', 'secret', 'old evidence', 1)`,
	} {
		if _, err := old.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}

	upgraded := openStore(t, home)
	if got := sizes(t, upgraded); got[1] != 2 || got[2] != 1 || got[5] != 3 || got[6] != 3 {
		t.Errorf("sizes = %v", got)
	}
	for text, want := range map[string]string{"first target": "e1", "second": "e2", "old evidence": "e1"} {
		var id string
		err := upgraded.db.QueryRow(`SELECT m.event_id FROM search_index i JOIN search_map m ON m.id = i.rowid
			WHERE search_index MATCH ?`, `"`+text+`"`).Scan(&id)
		if err != nil || id != want {
			t.Errorf("%q: %q %v", text, id, err)
		}
	}
}

func TestPruneDeletesLargeSessionsInBatches(t *testing.T) {
	ctx := context.Background()
	s := openStore(t, t.TempDir())
	const n = 3*pruneBatch + 7
	for i := range n {
		ingest(t, s, ev("big", event.ToolStarted, i, tool("Bash", "x")))
	}
	d, err := s.PruneIfDue(ctx, base.Add(100*24*time.Hour), base.Add(24*time.Hour))
	if err != nil || d.Events != n || d.Sessions != 1 {
		t.Fatalf("%+v %v", d, err)
	}
	if got := sizes(t, s); got != [7]int{} {
		t.Errorf("left: %v", got)
	}
}
