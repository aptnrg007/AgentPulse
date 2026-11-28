package hook

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aptnrg007/AgentPulse/internal/event"
	"github.com/aptnrg007/AgentPulse/internal/store"
)

func newHome(t *testing.T, config string) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("AGENTPULSE_HOME", home)
	// Generous: these tests are about behaviour, and -race is slow.
	if config == "" {
		config = "[hook]\ndeadline_ms = 5000\n"
	}
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	return home
}

func events(t *testing.T, home string) []event.Envelope {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(home, store.DBFile))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	list, err := db.ListEvents(context.Background(), store.EventFilter{})
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func spooled(t *testing.T, home string) string {
	t.Helper()
	files, err := store.SpoolFiles(home)
	if err != nil {
		t.Fatal(err)
	}
	var all []byte
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, data...)
	}
	return string(all)
}

func logged(t *testing.T, home string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(home, "logs", "hook.log"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(data)
}

func replay(t *testing.T, home string) {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(home, store.DBFile))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ReplaySpool(context.Background(), home, 0); err != nil {
		t.Fatal(err)
	}
}

func run(payload string) { Run(context.Background(), strings.NewReader(payload)) }

const stop = `{"session_id":"s1","hook_event_name":"Stop","prompt_id":"p1","cwd":"/w"}`

func TestRunStores(t *testing.T) {
	home := newHome(t, "")
	t.Setenv("CLAUDE_CODE_EXECPATH", "/x/claude/versions/2.1.332")
	run(stop)
	got := events(t, home)
	if len(got) != 1 || got[0].Kind != event.TurnCompleted || got[0].Provider.Version != "2.1.332" {
		t.Fatalf("events = %+v, log %s", got, logged(t, home))
	}
	if log := logged(t, home); log != "" {
		t.Errorf("log = %s", log)
	}
}

func TestRunBadInputIsDroppedWithoutLoggingIt(t *testing.T) {
	home := newHome(t, "")
	run("TOPSECRET not json")
	run(`{"hook_event_name":"Stop","last_assistant_message":"TOPSECRET"}`)
	if got := events(t, home); len(got) != 0 || spooled(t, home) != "" {
		t.Errorf("events %v, spool %q", got, spooled(t, home))
	}
	if log := logged(t, home); !strings.Contains(log, "event lost") || strings.Contains(log, "TOPSECRET") {
		t.Errorf("log = %s", log)
	}
}

func TestRunSpoolsWhenTheDatabaseFails(t *testing.T) {
	home := newHome(t, "")
	// A directory where the database should be cannot be opened.
	db := filepath.Join(home, store.DBFile)
	if err := os.Mkdir(db, 0o700); err != nil {
		t.Fatal(err)
	}
	run(stop)
	if s := spooled(t, home); !strings.Contains(s, `"turn.completed"`) {
		t.Fatalf("spool = %q, log %s", s, logged(t, home))
	}
	if err := os.Remove(db); err != nil {
		t.Fatal(err)
	}
	run(`{"session_id":"s1","hook_event_name":"SessionEnd","reason":"other"}`)
	if got := events(t, home); len(got) != 2 || spooled(t, home) != "" {
		t.Errorf("events = %d, spool %q", len(got), spooled(t, home))
	}
}

func TestRunSpoolsAtTheDeadline(t *testing.T) {
	home := newHome(t, "[hook]\ndeadline_ms = 200\n")
	// Hold the write lock, so that ingesting cannot finish.
	path := filepath.Join(home, store.DBFile)
	db, err := store.Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	unlock := lockDatabase(t, path)
	defer unlock()

	start := time.Now()
	run(stop)
	if elapsed := time.Since(start); elapsed > 600*time.Millisecond {
		t.Errorf("took %v with a 200ms deadline", elapsed)
	}
	if s := spooled(t, home); !strings.Contains(s, `"turn.completed"`) {
		t.Errorf("spool = %q, log %s", s, logged(t, home))
	}
}

func TestRunGivesUpOnStalledStdin(t *testing.T) {
	home := newHome(t, "[hook]\ndeadline_ms = 100\n")
	r, w := io.Pipe()
	defer w.Close()
	start := time.Now()
	Run(context.Background(), r)
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Errorf("took %v", elapsed)
	}
	if log := logged(t, home); !strings.Contains(log, "deadline") {
		t.Errorf("log = %s", log)
	}
}

func TestRunRecoversFromPanics(t *testing.T) {
	home := newHome(t, "")
	defer func(old func([]byte, time.Time) (event.Envelope, error)) { normalize = old }(normalize)
	normalize = func(p []byte, _ time.Time) (event.Envelope, error) { panic(string(p)) }
	run(`TOPSECRET`)
	if log := logged(t, home); !strings.Contains(log, "panic: string") || strings.Contains(log, "TOPSECRET") {
		t.Errorf("log = %s", log)
	}
}

func TestRunBrokenConfigStillRecordsAndCapturesNothing(t *testing.T) {
	home := newHome(t, "[capture]\nprompts = true\nnonsense = 1\n")
	run(`{"session_id":"s1","hook_event_name":"UserPromptSubmit","prompt_id":"p","prompt":"TOPSECRET"}`)
	// The default deadline applies here, and a slow machine may spool instead.
	if s := spooled(t, home); strings.Contains(s, "TOPSECRET") {
		t.Errorf("content spooled: %s", s)
	}
	replay(t, home)
	got := events(t, home)
	if len(got) != 1 || got[0].Content != nil {
		t.Errorf("events = %+v", got)
	}
}

func TestRunOversizedPayload(t *testing.T) {
	home := newHome(t, "[hook]\ndeadline_ms = 5000\nmax_stdin_bytes = 1000\n")
	key := "AKIA" + "IOSFODNN7EXAMPLE"
	run(`{"session_id":"s1","hook_event_name":"PostToolUse","tool_name":"Read",` +
		`"tool_input":{"file_path":"/w/big"},"tool_response":"` + key + " " + strings.Repeat("TOPSECRET ", 2000) +
		`","tool_use_id":"toolu_big","duration_ms":7}`)
	got := events(t, home)
	if len(got) != 1 || got[0].Correlation.ToolUseID != "toolu_big" || got[0].ProviderData["truncated"] != true ||
		len(got[0].Privacy.DetectorHits) != 1 {
		t.Fatalf("events = %+v, log %s", got, logged(t, home))
	}
	data, err := os.ReadFile(filepath.Join(home, store.DBFile))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte("TOPSECRET")) || bytes.Contains(data, []byte(key)) {
		t.Error("tool output reached the database")
	}
}

func TestClaudeVersion(t *testing.T) {
	for _, tt := range []struct{ execPath, aiAgent, want string }{
		{"/x/claude/versions/2.1.332", "", "2.1.332"},
		{"/usr/bin/claude", "claude-code_2-1-301_agent", "2.1.301"},
		{"", "something-else", ""},
	} {
		env := map[string]string{"CLAUDE_CODE_EXECPATH": tt.execPath, "AI_AGENT": tt.aiAgent}
		if got := claudeVersion(func(k string) string { return env[k] }); got != tt.want {
			t.Errorf("%+v: got %q", tt, got)
		}
	}
}

func TestTailWriter(t *testing.T) {
	long := strings.Repeat("0123456789", tailBytes)
	for _, chunk := range []int{1, 7, tailBytes, len(long)} {
		w := &tailWriter{}
		for rest := long; rest != ""; rest = rest[min(chunk, len(rest)):] {
			if _, err := w.Write([]byte(rest[:min(chunk, len(rest))])); err != nil {
				t.Fatal(err)
			}
		}
		if string(w.buf) != long[len(long)-tailBytes:] {
			t.Errorf("chunk %d: wrong tail of length %d", chunk, len(w.buf))
		}
	}
}

func TestRunPrunesAccordingToRetention(t *testing.T) {
	for config, want := range map[string]int{
		"[hook]\ndeadline_ms = 5000\n":                          1, // 90 days by default
		"[hook]\ndeadline_ms = 5000\n[retention]\ndays = 0\n":   2,
		"[hook]\ndeadline_ms = 5000\n[retention]\ndays = 400\n": 2,
	} {
		home := newHome(t, config)
		db, err := store.Open(context.Background(), filepath.Join(home, store.DBFile))
		if err != nil {
			t.Fatal(err)
		}
		old, err := normalize([]byte(`{"session_id":"old","hook_event_name":"Stop"}`), time.Now().AddDate(0, 0, -100))
		if err != nil {
			t.Fatal(err)
		}
		old.Privacy.DetectorHits, old.Output = []event.DetectorHit{}, nil
		if err := db.Ingest(context.Background(), old); err != nil {
			t.Fatal(err)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		run(stop)
		if got := events(t, home); len(got) != want {
			t.Errorf("%q: %d events, want %d; log %s", config, len(got), want, logged(t, home))
		}
	}
}
