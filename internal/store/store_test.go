package store

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/aptnrg007/AgentPulse/internal/event"
	_ "github.com/aptnrg007/AgentPulse/internal/golden" // for -update
)

var base = time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)

// ev builds a storable event at base+sec.
func ev(session string, kind event.Kind, sec int, change ...func(*event.Envelope)) event.Envelope {
	at := base.Add(time.Duration(sec) * time.Second)
	e := event.Envelope{
		Spec:         event.Spec,
		ID:           event.TimeID(at, []byte(session+string(kind))),
		Time:         at,
		Provider:     event.Provider{Name: "claude_code"},
		SessionID:    "claude_code:" + session,
		Kind:         kind,
		Privacy:      event.Privacy{DetectorHits: []event.DetectorHit{}},
		ProviderData: map[string]any{},
	}
	switch kind {
	case event.ToolStarted, event.ToolCompleted, event.ToolFailed:
		e.Tool = &event.Tool{Name: "Bash", Category: event.Shell, Target: "ls"}
	}
	for _, c := range change {
		c(&e)
	}
	return e
}

func data(key string, value any) func(*event.Envelope) {
	return func(e *event.Envelope) { e.ProviderData[key] = value }
}

func openStore(t testing.TB, home string) *Store {
	t.Helper()
	s, err := Open(context.Background(), filepath.Join(home, DBFile))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	return s
}

func ingest(t testing.TB, s *Store, events ...event.Envelope) {
	t.Helper()
	for _, e := range events {
		if err := s.Ingest(context.Background(), e); err != nil {
			t.Fatalf("%s: %v", e.Kind, err)
		}
	}
}

func session(t testing.TB, s *Store, id string) Session {
	t.Helper()
	v, err := s.GetSession(context.Background(), "claude_code:"+id, SessionFilter{})
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func count(t testing.TB, s *Store, table string) int {
	t.Helper()
	var n int
	if err := s.db.QueryRow("SELECT count(*) FROM " + table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestOpenAndMigrations(t *testing.T) {
	home := filepath.Join(t.TempDir(), "new dir?#%")
	s := openStore(t, home)
	ingest(t, s, ev("a", event.SessionStarted, 0))

	for pragma, want := range map[string]string{
		"journal_mode": "wal", "busy_timeout": "2000", "foreign_keys": "1", "user_version": "7",
	} {
		var got string
		if err := s.db.QueryRow("PRAGMA " + pragma).Scan(&got); err != nil || got != want {
			t.Errorf("%s = %q, %v; want %q", pragma, got, err, want)
		}
	}
	for _, path := range []string{DBFile, DBFile + "-wal"} {
		info, err := os.Stat(filepath.Join(home, path))
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v %v, want mode 0600", path, info, err)
		}
	}

	// Opening again must not re-run migrations or lose rows.
	if n := count(t, openStore(t, home), "events"); n != 1 {
		t.Errorf("events = %d after reopening", n)
	}

	if _, err := s.db.Exec("PRAGMA user_version = 99"); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(context.Background(), filepath.Join(home, DBFile)); err == nil || !strings.Contains(err.Error(), "newer") {
		t.Errorf("opening a newer schema: %v", err)
	}
}

func TestReadOnlyDatabaseRecovers(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores file permissions")
	}
	home := t.TempDir()
	path := filepath.Join(home, DBFile)
	open := func() (*Store, error) { return Open(context.Background(), path) }
	run := func(sec int) error {
		s, err := open()
		if err != nil {
			return err
		}
		return errors.Join(s.Ingest(context.Background(), ev("a", event.Notification, sec)), s.Close())
	}
	if err := run(0); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o400); err != nil {
		t.Fatal(err)
	}
	if err := run(1); err == nil {
		t.Fatal("wrote to a read-only database")
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := run(2); err != nil {
		t.Fatalf("after restoring permissions: %v", err)
	}
}

func TestIngestSession(t *testing.T) {
	repo := t.TempDir()
	sub := filepath.Join(repo, "pkg", "deep")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(repo, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	s := openStore(t, t.TempDir())
	events := []event.Envelope{
		ev("a", event.SessionStarted, 0, data("cwd", sub), data("model", "claude-x"), data("transcript_path", "/t.jsonl")),
		ev("a", event.PromptSubmitted, 1),
		ev("a", event.PromptSubmitted, 2, data("injected", true)),
		ev("a", event.ToolStarted, 3, data("cwd", repo)),
		ev("a", event.ToolFailed, 4),
		ev("a", event.TurnFailed, 5),
		ev("a", event.SessionEnded, 6, data("reason", "clear")),
	}
	ingest(t, s, events...)
	ingest(t, s, events...) // a second time must change nothing

	got := session(t, s, "a")
	want := Session{
		ID: "claude_code:a", Provider: "claude_code",
		ProjectID: event.ProjectID(repo), ProjectName: filepath.Base(repo), ProjectRoot: repo,
		StartedAt: base, EndedAt: base.Add(6 * time.Second), LastEventAt: base.Add(6 * time.Second),
		EndReason: "clear", Status: StatusEnded, Model: "claude-x", Cwd: repo, TranscriptPath: "/t.jsonl",
		PromptCount: 1, ToolCount: 1, ErrorCount: 2,
	}
	if got != want {
		t.Errorf("session:\n got %+v\nwant %+v", got, want)
	}
	if n := count(t, s, "events"); n != len(events) {
		t.Errorf("events = %d, want %d", n, len(events))
	}
	// The project is cached on the session and stamped on every event.
	stored, err := s.ListEvents(context.Background(), EventFilter{Kind: event.ToolFailed})
	if err != nil || len(stored) != 1 || stored[0].Project == nil || stored[0].Project.Root != repo {
		t.Errorf("stored event: %+v, %v", stored, err)
	}
}

func TestIngestOrderDoesNotMatter(t *testing.T) {
	// start, end, resume: open again; then end once more.
	start := ev("a", event.SessionStarted, 0, data("model", "old"), data("cwd", "/one"))
	end := ev("a", event.SessionEnded, 10, data("reason", "logout"))
	resume := ev("a", event.SessionStarted, 20, data("model", "new"), data("cwd", "/two"))
	tests := []struct {
		name   string
		events []event.Envelope
		status string
	}{
		{"in order", []event.Envelope{start, end, resume}, StatusActive},
		{"reversed", []event.Envelope{resume, end, start}, StatusActive},
		{"end last", []event.Envelope{resume, start, end}, StatusActive},
		{"only ended", []event.Envelope{end, start}, StatusEnded},
		{"ended again", []event.Envelope{ev("a", event.SessionEnded, 30), resume, start, end}, StatusEnded},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := openStore(t, t.TempDir())
			ingest(t, s, tt.events...)
			got := session(t, s, "a")
			if got.Status != tt.status {
				t.Errorf("status = %s, want %s", got.Status, tt.status)
			}
			if got.Status == StatusActive && !got.EndedAt.IsZero() {
				t.Errorf("active session has ended_at %v", got.EndedAt)
			}
			if !got.StartedAt.Equal(base) {
				t.Errorf("started_at = %v", got.StartedAt)
			}
			if len(tt.events) >= 3 && got.Model != "new" {
				t.Errorf("model = %q, want the latest", got.Model)
			}
		})
	}
}

func TestSessionCommits(t *testing.T) {
	at := func(root, head string) func(*event.Envelope) {
		return func(e *event.Envelope) { e.ProviderData["git_root"], e.ProviderData["git_head"] = root, head }
	}
	start := ev("a", event.SessionStarted, 0, at("/r", "c1"))
	turn1 := ev("a", event.TurnCompleted, 1, at("/r", "c2"))
	turn2 := ev("a", event.TurnCompleted, 2, at("/r", "c3"))
	elsewhere := ev("a", event.TurnCompleted, 3, at("/other", "x"))
	resume := ev("a", event.SessionStarted, 4, at("/r", "c9"))
	for name, order := range map[string][]event.Envelope{
		"in order": {start, turn1, turn2, elsewhere, resume},
		"reversed": {resume, elsewhere, turn2, turn1, start},
	} {
		s := openStore(t, t.TempDir())
		ingest(t, s, order...)
		got := session(t, s, "a")
		if got.GitRoot != "/r" || got.GitHeadStart != "c1" || got.GitHeadEnd != "c3" {
			t.Errorf("%s: %q %q %q", name, got.GitRoot, got.GitHeadStart, got.GitHeadEnd)
		}
	}
	// Recording that began part way through has no start to compare from.
	s := openStore(t, t.TempDir())
	ingest(t, s, turn1)
	if got := session(t, s, "a"); got.GitRoot != "" || got.GitHeadEnd != "" {
		t.Errorf("%+v", got)
	}
}

func TestSessionWithoutStartEndOrModel(t *testing.T) {
	s := openStore(t, t.TempDir())
	ingest(t, s, ev("a", event.PromptSubmitted, 0))
	got := session(t, s, "a")
	if !got.StartedAt.IsZero() || !got.EndedAt.IsZero() || got.Model != "" || got.ProjectID != "" {
		t.Errorf("got %+v", got)
	}
	list, err := s.ListSessions(context.Background(), SessionFilter{})
	if err != nil || len(list) != 1 {
		t.Fatalf("%v %v", list, err)
	}
	// A later event with a working directory gives it a project.
	ingest(t, s, ev("a", event.ToolStarted, 1, data("cwd", "/nowhere/x")))
	if got := session(t, s, "a"); got.ProjectRoot != "/nowhere/x" {
		t.Errorf("project root = %q", got.ProjectRoot)
	}
}

func TestRetryBusyStopsWithTheContext(t *testing.T) {
	home := t.TempDir()
	s := openStore(t, home)
	other := openStore(t, home)
	tx, err := other.db.Begin() // immediate: holds the write lock
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := s.Ingest(ctx, ev("a", event.SessionStarted, 0)); err == nil {
		t.Fatal("ingested while another writer held the lock")
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	ingest(t, s, ev("a", event.SessionStarted, 0))
}

func TestIngestRejects(t *testing.T) {
	s := openStore(t, t.TempDir())
	tests := map[string]event.Envelope{
		"malformed":        ev("a", event.SessionStarted, 0, func(e *event.Envelope) { e.Spec = "" }),
		"unapplied output": ev("a", event.SessionStarted, 0, func(e *event.Envelope) { e.Output = []byte("x") }),
		"unapplied content": ev("a", event.PromptSubmitted, 0, func(e *event.Envelope) {
			e.Content = &event.Content{Prompt: "x"}
		}),
	}
	home := t.TempDir()
	for name, e := range tests {
		if err := s.Ingest(context.Background(), e); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: Ingest = %v", name, err)
		}
		if err := AppendSpool(home, e); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: AppendSpool = %v", name, err)
		}
	}
	if files, err := SpoolFiles(home); err != nil || len(files) != 0 {
		t.Errorf("spool = %v, %v", files, err)
	}
}

func TestQueries(t *testing.T) {
	s := openStore(t, t.TempDir())
	ingest(t, s,
		ev("aaa1", event.SessionStarted, 0, data("cwd", "/w/alpha")),
		ev("aaa2", event.SessionStarted, 100, data("cwd", "/w/beta")),
		ev("bbb", event.SessionStarted, 200, data("cwd", "/w/alpha")),
		ev("bbb", event.ToolStarted, 201),
		ev("bbb", event.SessionEnded, 202),
	)
	ctx := context.Background()
	now := base.Add(time.Hour + 50*time.Second)
	ids := func(f SessionFilter) string {
		t.Helper()
		f.IdleTimeout, f.Now = time.Hour, now
		list, err := s.ListSessions(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, v := range list {
			out = append(out, strings.TrimPrefix(v.ID, "claude_code:")+"/"+v.Status)
		}
		return strings.Join(out, " ")
	}
	for _, tt := range []struct {
		filter SessionFilter
		want   string
	}{
		{SessionFilter{}, "bbb/ended aaa2/active aaa1/abandoned"},
		{SessionFilter{Project: "alpha"}, "bbb/ended aaa1/abandoned"},
		{SessionFilter{Search: "W/BET"}, "aaa2/active"},
		{SessionFilter{Search: "aaa"}, "aaa2/active aaa1/abandoned"},
		{SessionFilter{Search: "%"}, ""},
		{SessionFilter{Project: "/w/beta"}, "aaa2/active"},
		{SessionFilter{Since: base.Add(100 * time.Second)}, "bbb/ended aaa2/active"},
		{SessionFilter{Status: StatusAbandoned}, "aaa1/abandoned"},
		{SessionFilter{Limit: 1}, "bbb/ended"},
	} {
		if got := ids(tt.filter); got != tt.want {
			t.Errorf("%+v: %q, want %q", tt.filter, got, tt.want)
		}
	}

	for prefix, wantErr := range map[string]error{
		"bbb": nil, "bb": nil, "aaa1": nil, "claude_code:aaa2": nil, "claude_code:b": nil,
		"aaa": ErrAmbiguous, "zzz": ErrNotFound, "": ErrNotFound, "%": ErrNotFound, "laude": ErrNotFound,
	} {
		if _, err := s.GetSession(ctx, prefix, SessionFilter{}); !errors.Is(err, wantErr) {
			t.Errorf("GetSession(%q) = %v, want %v", prefix, err, wantErr)
		}
	}

	kinds := func(f EventFilter) string {
		t.Helper()
		list, err := s.ListEvents(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, e := range list {
			out = append(out, string(e.Kind))
		}
		return strings.Join(out, " ")
	}
	for _, tt := range []struct {
		filter EventFilter
		want   string
	}{
		{EventFilter{SessionID: "claude_code:bbb"}, "session.started tool.started session.ended"},
		{EventFilter{Limit: 2}, "tool.started session.ended"},
		{EventFilter{Kind: event.ToolStarted}, "tool.started"},
		{EventFilter{Since: base.Add(202 * time.Second)}, "session.ended"},
	} {
		if got := kinds(tt.filter); got != tt.want {
			t.Errorf("%+v: %q, want %q", tt.filter, got, tt.want)
		}
	}
}

func TestSpool(t *testing.T) {
	home := t.TempDir()
	for i := range 300 { // enough to rotate
		e := ev("a", event.ToolStarted, i)
		if err := AppendSpool(home, e); err != nil {
			t.Fatal(err)
		}
	}
	files, err := SpoolFiles(home)
	if err != nil || len(files) < 2 {
		t.Fatalf("files = %v, %v; want rotation", files, err)
	}
	saved := map[string][]byte{}
	for _, f := range files {
		content, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		saved[f] = content
	}

	s := openStore(t, home)
	ctx := context.Background()
	if r, err := s.ReplaySpool(ctx, home, 1); err != nil || r.Ingested == 0 || r.Ingested >= 300 {
		t.Fatalf("one file: %+v, %v", r, err)
	}
	if left, _ := SpoolFiles(home); len(left) != len(files)-1 {
		t.Errorf("%d files left of %d", len(left), len(files))
	}
	if _, err := s.ReplaySpool(ctx, home, 0); err != nil {
		t.Fatal(err)
	}
	if left, _ := SpoolFiles(home); len(left) != 0 {
		t.Errorf("left: %v", left)
	}
	if n, c := count(t, s, "events"), session(t, s, "a").ToolCount; n != 300 || c != 300 {
		t.Fatalf("events = %d, tool_count = %d, want 300", n, c)
	}

	// The same spool again changes nothing.
	for path, content := range saved {
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.ReplaySpool(ctx, home, 0); err != nil {
		t.Fatal(err)
	}
	if n, c := count(t, s, "events"), session(t, s, "a").ToolCount; n != 300 || c != 300 {
		t.Errorf("after replaying twice: events = %d, tool_count = %d", n, c)
	}
}

func TestSpoolBadLinesAndFailures(t *testing.T) {
	home := t.TempDir()
	if err := AppendSpool(home, ev("a", event.SessionStarted, 0)); err != nil {
		t.Fatal(err)
	}
	files, _ := SpoolFiles(home)
	if err := appendTo(files[0], []byte("{\"torn\n{}\n")); err != nil {
		t.Fatal(err)
	}
	if err := AppendSpool(home, ev("a", event.SessionEnded, 1)); err != nil {
		t.Fatal(err)
	}
	s := openStore(t, home)

	// A database that cannot be written keeps the file.
	if _, err := s.db.Exec("PRAGMA query_only = 1"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReplaySpool(context.Background(), home, 0); err == nil {
		t.Fatal("replay into a read-only database succeeded")
	}
	if left, _ := SpoolFiles(home); len(left) != 1 {
		t.Fatalf("spool file was not kept: %v", left)
	}
	if _, err := s.db.Exec("PRAGMA query_only = 0"); err != nil {
		t.Fatal(err)
	}

	r, err := s.ReplaySpool(context.Background(), home, 0)
	if err != nil || r != (ReplayResult{Ingested: 2, Rejected: 2}) {
		t.Fatalf("%+v, %v", r, err)
	}
	rejected, err := os.ReadFile(filepath.Join(home, spoolDir, rejectedFile))
	if err != nil || string(rejected) != "{\"torn\n{}\n" {
		t.Errorf("rejected = %q, %v", rejected, err)
	}
}

func TestConcurrentSpool(t *testing.T) {
	home := t.TempDir()
	s := openStore(t, home)
	var writers sync.WaitGroup
	for w := range 8 {
		writers.Go(func() {
			for i := range 50 {
				e := ev(fmt.Sprint("w", w), event.ToolStarted, i)
				if err := AppendSpool(home, e); err != nil {
					t.Error(err)
				}
			}
		})
	}
	// Replaying while writing must lose nothing.
	done := make(chan struct{})
	go func() { writers.Wait(); close(done) }()
	for finished := false; !finished; {
		select {
		case <-done:
			finished = true
		default:
		}
		if _, err := s.ReplaySpool(context.Background(), home, 0); err != nil {
			t.Fatal(err)
		}
	}
	if n := count(t, s, "events"); n != 400 {
		t.Errorf("events = %d, want 400", n)
	}
}

const (
	writers   = 50
	processes = 20
	perWriter = 50
)

// writeEvents ingests a session's worth of events.
func writeEvents(ctx context.Context, s *Store, writer int) error {
	// Half share one session, so that counters are contended.
	name := "shared"
	if writer%2 == 1 {
		name = fmt.Sprint("own", writer)
	}
	for i := range perWriter {
		e := ev(name, event.ToolStarted, writer*perWriter+i, data("cwd", "/w/app"))
		if err := s.Ingest(ctx, e); err != nil {
			return err
		}
	}
	return nil
}

func checkCounts(t *testing.T, s *Store, writerCount int) {
	t.Helper()
	want := writerCount * perWriter
	if n := count(t, s, "events"); n != want {
		t.Errorf("events = %d, want %d", n, want)
	}
	var tools int
	if err := s.db.QueryRow("SELECT sum(tool_count) FROM sessions").Scan(&tools); err != nil || tools != want {
		t.Errorf("sum(tool_count) = %d, %v; want %d", tools, err, want)
	}
	if got := session(t, s, "shared").ToolCount; got != (writerCount+1)/2*perWriter {
		t.Errorf("shared tool_count = %d", got)
	}
}

func TestConcurrentGoroutines(t *testing.T) {
	s := openStore(t, t.TempDir())
	var wg sync.WaitGroup
	for w := range writers {
		wg.Go(func() {
			if err := writeEvents(context.Background(), s, w); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	checkCounts(t, s, writers)
}

// TestHelperProcess is not a test: TestConcurrentProcesses runs it.
func TestHelperProcess(t *testing.T) {
	home := os.Getenv("STORE_HELPER_HOME")
	if home == "" {
		t.Skip("helper process only")
	}
	writer, err := strconv.Atoi(os.Getenv("STORE_HELPER_WRITER"))
	if err != nil {
		t.Fatal(err)
	}
	s := openStore(t, home)
	if err := writeEvents(context.Background(), s, writer); err != nil {
		t.Fatal(err)
	}
}

func TestConcurrentProcesses(t *testing.T) {
	home := t.TempDir() // new, so the processes also race to create it
	var wg sync.WaitGroup
	for w := range processes {
		wg.Go(func() {
			cmd := exec.Command(os.Args[0], "-test.run=^TestHelperProcess$", "-test.v")
			cmd.Env = append(os.Environ(), "STORE_HELPER_HOME="+home, "STORE_HELPER_WRITER="+strconv.Itoa(w))
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Errorf("writer %d: %v\n%s", w, err, out)
			}
		})
	}
	wg.Wait()
	checkCounts(t, openStore(t, home), processes)
}

func TestSpoolSurvivesATornLine(t *testing.T) {
	home := t.TempDir()
	if err := AppendSpool(home, ev("a", event.SessionStarted, 0)); err != nil {
		t.Fatal(err)
	}
	files, _ := SpoolFiles(home)
	// A writer that died part way through, leaving no newline.
	if err := appendTo(files[0], []byte(`{"spec":"agentpulse.ev`)); err != nil {
		t.Fatal(err)
	}
	if err := AppendSpool(home, ev("a", event.SessionEnded, 1)); err != nil {
		t.Fatal(err)
	}
	r, err := openStore(t, home).ReplaySpool(context.Background(), home, 0)
	if err != nil || r != (ReplayResult{Ingested: 2, Rejected: 1}) {
		t.Errorf("%+v %v", r, err)
	}
}

// TestHelperFullDisk is not a test: TestFullDisk runs it in a process whose
// files cannot grow past a limit.
func TestHelperFullDisk(t *testing.T) {
	home := os.Getenv("STORE_FULL_HOME")
	if home == "" {
		t.Skip("helper process only")
	}
	signal.Ignore(syscall.SIGXFSZ)
	if err := AppendSpool(home, ev("a", event.Notification, 0)); err != nil {
		t.Fatal(err)
	}
	files, _ := SpoolFiles(home)
	before, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	var old syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_FSIZE, &old); err != nil {
		t.Fatal(err)
	}
	// Room for only part of the next line.
	limit := syscall.Rlimit{Cur: uint64(len(before)) + 40, Max: old.Max}
	if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &limit); err != nil {
		t.Fatal(err)
	}
	werr := AppendSpool(home, ev("a", event.Notification, 1))
	if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &old); err != nil {
		t.Fatal(err)
	}
	if werr == nil {
		t.Fatal("wrote past the limit")
	}
	after, err := os.ReadFile(files[0])
	if err != nil || !bytes.Equal(after, before) {
		t.Fatalf("a partial line was left: %q", after[len(before):])
	}
	if err := AppendSpool(home, ev("a", event.Notification, 2)); err != nil {
		t.Fatal(err)
	}
}

func TestFullDiskWhileSpooling(t *testing.T) {
	if runtime.GOOS == "darwin" {
		// Seen in CI: the file size limit does not stop this append there, so
		// it cannot stand in for a full disk. TestSpoolSurvivesATornLine
		// covers recovery.
		t.Skip("cannot simulate a partial write with RLIMIT_FSIZE on macOS")
	}
	home := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperFullDisk$", "-test.v")
	cmd.Env = append(os.Environ(), "STORE_FULL_HOME="+home)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	r, err := openStore(t, home).ReplaySpool(context.Background(), home, 0)
	if err != nil || r != (ReplayResult{Ingested: 2}) {
		t.Errorf("%+v %v", r, err)
	}
}

func TestFullDatabase(t *testing.T) {
	ctx := context.Background()
	s := openStore(t, t.TempDir())
	ingest(t, s, ev("a", event.SessionStarted, 0))
	var pages int
	if err := s.db.QueryRow("PRAGMA page_count").Scan(&pages); err != nil {
		t.Fatal(err)
	}
	limit := func(n int) {
		t.Helper()
		if _, err := s.db.Exec(fmt.Sprintf("PRAGMA max_page_count = %d", n)); err != nil {
			t.Fatal(err)
		}
	}
	limit(pages)
	stored, failed := 1, event.Envelope{}
	for i := 1; i < 2000; i++ {
		e := ev("a", event.ToolStarted, i)
		if err := s.Ingest(ctx, e); err != nil {
			if !strings.Contains(err.Error(), "full") {
				t.Fatal(err)
			}
			failed = e
			break
		}
		stored++
	}
	if failed.ID == "" {
		t.Fatal("the database never filled")
	}
	// Nothing of the failed event is left: no row and no count.
	if n, tools := count(t, s, "events"), session(t, s, "a").ToolCount; n != stored || tools != stored-1 {
		t.Errorf("events %d, tools %d; want %d and %d", n, tools, stored, stored-1)
	}
	limit(pages + 1000)
	ingest(t, s, failed)
	if err := s.QuickCheck(ctx); err != nil {
		t.Error(err)
	}
}
