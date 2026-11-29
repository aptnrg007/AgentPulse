package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/aptnrg007/AgentPulse/internal/event/eventtest"
	"github.com/aptnrg007/AgentPulse/internal/golden"
	"github.com/aptnrg007/AgentPulse/internal/privacy"
	"github.com/aptnrg007/AgentPulse/internal/provider/claude"
	"github.com/aptnrg007/AgentPulse/internal/store"
)

// testdata is absolute: the tests change directory.
var testdata, _ = filepath.Abs("testdata")

var seedStart = time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)

// seed stores two sessions: a full one with a subagent, and one that began
// mid-way and never ended.
func seed(t *testing.T) {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(os.Getenv("AGENTPULSE_HOME"), store.DBFile))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	send := func(session string, offset time.Duration, fields string) {
		t.Helper()
		e, err := claude.Normalize([]byte(`{"session_id":"`+session+`",`+fields+`}`), seedStart.Add(offset))
		if err != nil {
			t.Fatal(err)
		}
		privacy.Apply(&e, privacy.Policy{ScanBytes: 1 << 16})
		if err := db.Ingest(context.Background(), e); err != nil {
			t.Fatal(err)
		}
	}
	const (
		a    = "aaaaaaaa-1111-2222-3333-444444444444"
		b    = "bbbbbbbb-1111-2222-3333-444444444444"
		cwd  = `"cwd":"/work/shop","prompt_id":"p1",`
		sec  = time.Second
		bash = `"tool_name":"Bash",`
	)
	tool := func(hook, id, name, input, rest string) string {
		return cwd + `"hook_event_name":"` + hook + `","tool_use_id":"` + id + `","tool_name":"` + name +
			`","tool_input":` + input + rest
	}

	send(a, 0, `"hook_event_name":"SessionStart","cwd":"/work/shop","model":"claude-sonnet-5-5","source":"startup"`)
	send(a, 1*sec, cwd+`"hook_event_name":"UserPromptSubmit","prompt":"fix the cart"`)
	send(a, 2*sec, tool("PreToolUse", "t1", "Read", `{"file_path":"/work/shop/cart.py"}`, ""))
	send(a, 3*sec, tool("PostToolUse", "t1", "Read", `{"file_path":"/work/shop/cart.py"}`, `,"duration_ms":7`))
	send(a, 4*sec, tool("PreToolUse", "t2", "Agent", `{"subagent_type":"Explore"}`, ""))
	send(a, 5*sec, cwd+`"hook_event_name":"SubagentStart","agent_id":"ag1","agent_type":"Explore"`)
	send(a, 5*sec, tool("PostToolUse", "t2", "Agent", `{"subagent_type":"Explore"}`, `,"duration_ms":9`))
	// The main thread and the subagent interleave.
	send(a, 6*sec, tool("PreToolUse", "t3", "Bash", `{"command":"python3 -m unittest"}`, ""))
	send(a, 7*sec, tool("PreToolUse", "t4", "Bash", `{"command":"ls\n\u001b[31mred"}`, `,"agent_id":"ag1","agent_type":"Explore"`))
	send(a, 8*sec, tool("PostToolUseFailure", "t3", "Bash", `{"command":"python3 -m unittest"}`,
		`,"duration_ms":1500,"error":"Exit code 1\nboom"`))
	send(a, 9*sec, tool("PostToolUse", "t4", "Bash", `{"command":"ls"}`, `,"duration_ms":20,"agent_id":"ag1","agent_type":"Explore"`))
	send(a, 10*sec, tool("PreToolUse", "t5", "Bash", `{"command":"rm -rf build"}`, ""))
	send(a, 10*sec, cwd+`"hook_event_name":"PermissionRequest",`+bash+`"tool_input":{"command":"rm -rf build"}`)
	send(a, 11*sec, cwd+`"hook_event_name":"SubagentStop","agent_id":"ag1","agent_type":"Explore"`)
	send(a, 12*sec, cwd+`"hook_event_name":"UserPromptSubmit","prompt":"<agent-message from=\"ag1\">done"`)
	send(a, 13*sec, cwd+`"hook_event_name":"Stop"`)
	send(a, 14*sec, cwd+`"hook_event_name":"SubagentStop","agent_id":"background","agent_type":""`)
	send(a, 70*sec, cwd+`"hook_event_name":"PreCompact","trigger":"manual"`)
	send(a, 90*sec, cwd+`"hook_event_name":"SessionEnd","reason":"prompt_input_exit"`)

	send(b, 2*time.Minute, `"hook_event_name":"UserPromptSubmit","prompt_id":"p9","prompt":"hello"`)
}

// reading prepares a seeded home with a fixed clock and zone.
func reading(t *testing.T) (home string) {
	t.Helper()
	sandbox(t)
	home = os.Getenv("AGENTPULSE_HOME")
	oldNow, oldZone := now, zone
	t.Cleanup(func() { now, zone = oldNow, oldZone })
	now = func() time.Time { return seedStart.Add(3 * time.Hour) }
	zone = time.UTC
	seed(t)
	return home
}

func TestReadGolden(t *testing.T) {
	reading(t)
	for name, args := range map[string][]string{
		"sessions_list":      {"sessions", "list"},
		"sessions_list_json": {"sessions", "list", "--json", "--limit", "1"},
		"sessions_list_proj": {"sessions", "list", "--project", "shop"},
		"sessions_show":      {"sessions", "show", "aaaa"},
		"sessions_show_bare": {"sessions", "show", "bbbb"},
		"events_list":        {"events", "list", "--session", "aaaa", "--limit", "4"},
		"events_list_kind":   {"events", "list", "--kind", "tool.failed", "--since", "1d"},
	} {
		t.Run(name, func(t *testing.T) {
			golden.Assert(t, filepath.Join(testdata, name+".golden"), []byte(execute(t, args...)))
		})
	}
}

func TestReadJSONAndEmpty(t *testing.T) {
	reading(t)
	var events []struct {
		Kind        string `json:"kind"`
		Correlation struct {
			ToolUseID string `json:"tool_use_id"`
		} `json:"correlation"`
	}
	if err := json.Unmarshal([]byte(execute(t, "events", "list", "--json", "--limit", "0")), &events); err != nil || len(events) != 20 {
		t.Fatalf("%d events, %v", len(events), err)
	}
	var shown struct {
		Session json.RawMessage   `json:"session"`
		Events  []json.RawMessage `json:"events"`
	}
	if err := json.Unmarshal([]byte(execute(t, "sessions", "show", "aaaa", "--json")), &shown); err != nil || len(shown.Events) != 19 {
		t.Fatalf("%d events, %v", len(shown.Events), err)
	}
	for args, want := range map[string]string{
		"sessions list --since 1m":      "no sessions\n",
		"events list --kind nope":       "no events\n",
		"events list --since 1m --json": "[]\n",
	} {
		if got := execute(t, strings.Fields(args)...); got != want {
			t.Errorf("%s: %q", args, got)
		}
	}
	for _, args := range []string{"sessions show zzz", "sessions list --since soon", "sessions list --since -1d"} {
		cmd := New()
		cmd.SetOut(&strings.Builder{})
		cmd.SetErr(&strings.Builder{})
		cmd.SetArgs(strings.Fields(args))
		if err := cmd.Execute(); err == nil {
			t.Errorf("%s succeeded", args)
		}
	}
}

func TestStatusGolden(t *testing.T) {
	home := reading(t)
	size := regexp.MustCompile(`(Size +)[0-9.]+ KB`)
	normalize := func(out string) []byte {
		out = strings.ReplaceAll(out, filepath.Dir(home), "$DIR")
		out = strings.ReplaceAll(out, "("+runtime.GOOS+"/"+runtime.GOARCH+")", "($OS/$ARCH)")
		return []byte(size.ReplaceAllString(out, "${1}N KB"))
	}
	golden.Assert(t, filepath.Join(testdata, "status_not_installed.golden"), normalize(execute(t, "status")))

	// A spooled event is replayed by status.
	e, err := claude.Normalize([]byte(`{"session_id":"cccc","hook_event_name":"Stop"}`), seedStart.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	privacy.Apply(&e, privacy.Policy{})
	if err := store.AppendSpool(home, e); err != nil {
		t.Fatal(err)
	}
	stubInventory(t)
	execute(t, "install", "claude")
	golden.Assert(t, filepath.Join(testdata, "status_replayed.golden"), normalize(execute(t, "status")))
}

// stubInventory keeps what install records the same on every machine, and away
// from the real claude command.
func stubInventory(t *testing.T) {
	t.Helper()
	oldHost, oldVersion, oldNow := hostName, claude.InstalledVersion, now
	t.Cleanup(func() { hostName, claude.InstalledVersion, now = oldHost, oldVersion, oldNow })
	hostName = func() (string, error) { return "testhost", nil }
	claude.InstalledVersion = func(context.Context) (string, error) { return claude.TestedVersion + " (Claude Code)\n", nil }
	now = func() time.Time { return seedStart.Add(24 * time.Hour) }
}

// healthy sets up a home in which every doctor check passes.
func healthy(t *testing.T) (userFile, projectFile, home string) {
	t.Helper()
	home = reading(t)
	dir := filepath.Dir(home)
	userFile = filepath.Join(dir, "home", ".claude", "settings.json")
	projectFile = filepath.Join(dir, "project", ".claude", "settings.local.json")

	binary := filepath.Join(dir, "bin", "agentpulse")
	write(t, binary, "#!/bin/sh\n", 0o700)
	binary, err := filepath.EvalSymlinks(binary)
	if err != nil {
		t.Fatal(err)
	}
	executable = func() (string, error) { return binary, nil }
	oldHost, oldInstalled := hostName, claude.InstalledVersion
	t.Cleanup(func() { hostName, claude.InstalledVersion = oldHost, oldInstalled })
	hostName = func() (string, error) { return "testhost", nil }
	claude.InstalledVersion = func(context.Context) (string, error) { return claude.TestedVersion, nil }
	execute(t, "install", "claude")

	oldManaged, oldVersion := claude.ManagedSettings, claude.InstalledVersion
	t.Cleanup(func() { claude.ManagedSettings, claude.InstalledVersion = oldManaged, oldVersion })
	managed := filepath.Join(dir, "managed-settings.json")
	claude.ManagedSettings = func() string { return managed }
	claude.InstalledVersion = func(context.Context) (string, error) { return claude.TestedVersion + " (Claude Code)\n", nil }
	return userFile, projectFile, home
}

func write(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

func doctor(t *testing.T) (string, error) {
	t.Helper()
	cmd := New()
	out := &strings.Builder{}
	cmd.SetOut(out)
	cmd.SetErr(&strings.Builder{})
	cmd.SetArgs([]string{"doctor"})
	err := cmd.ExecuteContext(t.Context())
	return out.String(), err
}

func TestDoctorHealthy(t *testing.T) {
	_, _, home := healthy(t)
	out, err := doctor(t)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	// The temp dir may be reached through a symlink, as /var is on macOS, and
	// doctor shows the binary's resolved path.
	resolved, err := filepath.EvalSymlinks(filepath.Dir(home))
	if err != nil {
		t.Fatal(err)
	}
	out = strings.NewReplacer(resolved, "$DIR", filepath.Dir(home), "$DIR").Replace(out)
	golden.Assert(t, filepath.Join(testdata, "doctor_healthy.golden"), []byte(out))
}

func TestDoctorFindings(t *testing.T) {
	type env struct{ user, project, home, binary string }
	replaceIn := func(t *testing.T, path, old, new string) {
		data, err := os.ReadFile(path)
		if err != nil || !strings.Contains(string(data), old) {
			t.Fatalf("%s lacks %q: %v", path, old, err)
		}
		write(t, path, strings.ReplaceAll(string(data), old, new), 0o600)
	}
	tests := []struct {
		name    string
		breakIt func(*testing.T, env)
		mark    string // ✗ fails the command, ! does not
		want    string
	}{
		{"broken config", func(t *testing.T, e env) { write(t, filepath.Join(e.home, "config.toml"), "x=1", 0o600) },
			"✗", "config:"},
		{"hooks not installed", func(t *testing.T, e env) { write(t, e.user, "{}", 0o600) },
			"✗", "no hooks are installed"},
		{"invalid settings", func(t *testing.T, e env) { write(t, e.project, "{,}", 0o600) },
			"✗", "settings:"},
		{"binary missing", func(t *testing.T, e env) {
			if err := os.Remove(e.binary); err != nil {
				t.Fatal(err)
			}
		}, "✗", "missing or not executable"},
		{"binary not executable", func(t *testing.T, e env) {
			if err := os.Chmod(e.binary, 0o600); err != nil {
				t.Fatal(err)
			}
		}, "✗", "missing or not executable"},
		{"another binary", func(t *testing.T, e env) {
			other := filepath.Join(filepath.Dir(e.home), "other", "agentpulse")
			write(t, other, "", 0o700)
			replaceIn(t, e.user, e.binary, other)
		}, "✗", "settings run"},
		{"event missing", func(t *testing.T, e env) { replaceIn(t, e.user, `"PreCompact"`, `"Elsewhere"`) },
			"✗", "1 of 15 not registered: PreCompact"},
		{"disabled by user", func(t *testing.T, e env) { replaceIn(t, e.user, "{\n", "{\n\"disableAllHooks\": true,\n") },
			"✗", "disableAllHooks is true"},
		{"disabled by project", func(t *testing.T, e env) {
			write(t, filepath.Join(filepath.Dir(e.project), "settings.json"), `{"disableAllHooks":true}`, 0o600)
		}, "✗", "disableAllHooks is true"},
		{"disabled locally", func(t *testing.T, e env) { write(t, e.project, `{"disableAllHooks":true}`, 0o600) },
			"✗", "disableAllHooks is true"},
		{"managed hooks only", func(t *testing.T, e env) { write(t, claude.ManagedSettings(), `{"allowManagedHooksOnly":true}`, 0o600) },
			"!", "allowManagedHooksOnly"},
		{"corrupt database", func(t *testing.T, e env) {
			for _, suffix := range []string{"-wal", "-shm"} {
				_ = os.Remove(filepath.Join(e.home, store.DBFile+suffix))
			}
			write(t, filepath.Join(e.home, store.DBFile), strings.Repeat("not a database ", 100), 0o600)
		}, "✗", "database:"},
		{"spool backlog", func(t *testing.T, e env) { write(t, filepath.Join(e.home, "spool", "1.jsonl"), "{}\n", 0o600) },
			"✗", "spool: 1 files waiting"},
		{"rejected lines", func(t *testing.T, e env) { write(t, store.RejectedPath(e.home), "{}\n", 0o600) },
			"!", "could not be stored"},
		{"stale", func(*testing.T, env) { now = func() time.Time { return seedStart.Add(30 * 24 * time.Hour) } },
			"!", "last event: 29 days ago"},
		{"newer claude", func(*testing.T, env) {
			claude.InstalledVersion = func(context.Context) (string, error) { return "9.0.0 (Claude Code)", nil }
		}, "!", "9.0.0 is newer"},
		{"no claude", func(*testing.T, env) {
			claude.InstalledVersion = func(context.Context) (string, error) { return "", os.ErrNotExist }
		}, "!", "could not be read"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			user, project, home := healthy(t)
			binary, err := executable()
			if err != nil {
				t.Fatal(err)
			}
			tt.breakIt(t, env{user, project, home, binary})
			mark, want := tt.mark, tt.want
			out, err := doctor(t)
			found := false
			for _, line := range strings.Split(out, "\n") {
				found = found || strings.HasPrefix(line, mark+" ") && strings.Contains(line, want)
			}
			if !found {
				t.Errorf("no %q line containing %q:\n%s", mark, want, out)
			}
			if (err != nil) != (mark == "✗") {
				t.Errorf("err = %v for a %q finding\n%s", err, mark, out)
			}
			if !strings.Contains(out, "fix: ") {
				t.Errorf("no fix hint:\n%s", out)
			}
		})
	}
}

func TestSessionsExport(t *testing.T) {
	reading(t)
	out := execute(t, "sessions", "export", "aaaa")
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(lines) != 19 {
		t.Fatalf("%d lines", len(lines))
	}
	for _, line := range lines {
		if err := eventtest.Validate([]byte(line)); err != nil {
			t.Fatalf("%v: %s", err, line)
		}
	}
	file := filepath.Join(t.TempDir(), "s.jsonl")
	if got := execute(t, "sessions", "export", "aaaa", "-o", file); !strings.Contains(got, "wrote 19 events") {
		t.Errorf("%q", got)
	}
	data, err := os.ReadFile(file)
	if err != nil || string(data) != out {
		t.Errorf("file differs: %v", err)
	}
	if info, err := os.Stat(file); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("mode: %v %v", info.Mode(), err)
	}
	cmd := New()
	cmd.SetOut(&strings.Builder{})
	cmd.SetErr(&strings.Builder{})
	cmd.SetArgs([]string{"sessions", "export", "aaaa", "-o", file})
	if err := cmd.Execute(); err == nil {
		t.Error("overwrote an existing file")
	}
}
