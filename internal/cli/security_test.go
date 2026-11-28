package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aptnrg007/AgentPulse/internal/privacy"
	"github.com/aptnrg007/AgentPulse/internal/provider/claude"
	"github.com/aptnrg007/AgentPulse/internal/security"
	"github.com/aptnrg007/AgentPulse/internal/store"
)

// seedUnscanned stores events as an older version would have: without findings.
func seedUnscanned(t *testing.T) {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(os.Getenv("AGENTPULSE_HOME"), store.DBFile))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	send := func(offset int, hook, tool, id string, input map[string]any) {
		raw, err := json.Marshal(map[string]any{"session_id": "aaaaaaaa-1", "cwd": "/w/app",
			"hook_event_name": hook, "tool_name": tool, "tool_use_id": id, "tool_input": input})
		if err != nil {
			t.Fatal(err)
		}
		e, err := claude.Normalize(raw, seedStart.Add(time.Duration(offset)*time.Second))
		if err != nil {
			t.Fatal(err)
		}
		privacy.Apply(&e, privacy.Policy{ScanBytes: 1 << 16})
		if err := db.Ingest(context.Background(), e); err != nil {
			t.Fatal(err)
		}
	}
	send(1, "PreToolUse", "Bash", "t1", map[string]any{"command": "git push --force origin main"})
	send(2, "PostToolUse", "Bash", "t1", map[string]any{"command": "git push --force origin main"})
	send(3, "PreToolUse", "Read", "t2", map[string]any{"file_path": "/w/app/.env"})
	send(4, "PreToolUse", "Bash", "t3", map[string]any{"command": "echo " + strings.Repeat("x", 600)})
}

func TestSecurityCommands(t *testing.T) {
	sandbox(t)
	oldNow, oldZone := now, time.Local
	t.Cleanup(func() { now, time.Local = oldNow, oldZone })
	now = func() time.Time { return seedStart.Add(time.Hour) }
	time.Local = time.UTC
	seedUnscanned(t)

	if got := execute(t, "security", "findings", "list"); got != "no findings\n" {
		t.Fatalf("before a scan: %q", got)
	}
	got := execute(t, "security", "scan")
	for _, want := range []string{"scanned 4 events: 2 new findings", "only what was stored", "1 commands were stored cut to 512"} {
		if !strings.Contains(got, want) {
			t.Errorf("scan output lacks %q:\n%s", want, got)
		}
	}
	if got := execute(t, "security", "scan"); !strings.Contains(got, "0 new findings") {
		t.Errorf("second scan: %s", got)
	}

	var findings []store.Finding
	if err := json.Unmarshal([]byte(execute(t, "security", "findings", "list", "--json")), &findings); err != nil || len(findings) != 2 {
		t.Fatalf("%v %v", findings, err)
	}
	push, env := findings[0], findings[1]
	if push.Severity != "high" || push.Rule != "cmd.git_force_push_main" || env.Rule != "file.env" {
		t.Fatalf("%+v %+v", push, env)
	}
	listed := execute(t, "security", "findings", "list", "--severity", "high", "--session", "aaaa", "--since", "1d")
	if !strings.Contains(listed, push.ID[:12]) || !strings.Contains(listed, "git push --force origin main") ||
		strings.Contains(listed, "file.env") {
		t.Errorf("list = %s", listed)
	}

	if got := execute(t, "security", "findings", "ack", strings.ToUpper(push.ID[:12])); !strings.Contains(got, "acknowledged") {
		t.Errorf("ack = %q", got)
	}
	execute(t, "security", "findings", "dismiss", env.ID[:12])
	execute(t, "security", "scan") // must not reopen either
	if got := execute(t, "security", "findings", "list"); got != "no findings\n" {
		t.Errorf("open after triage: %q", got)
	}
	all := execute(t, "security", "findings", "list", "--status", "all")
	if !strings.Contains(all, "acknowledged") || !strings.Contains(all, "dismissed") {
		t.Errorf("all = %s", all)
	}
	execute(t, "security", "findings", "reopen", push.ID)

	for _, args := range []string{"security findings ack zzzz", "security findings list --status nope",
		"security findings list --severity urgent", "security findings ack"} {
		cmd := New()
		cmd.SetOut(&strings.Builder{})
		cmd.SetErr(&strings.Builder{})
		cmd.SetArgs(strings.Fields(args))
		if err := cmd.Execute(); err == nil {
			t.Errorf("%s succeeded", args)
		}
	}
}

func TestScanWarnsAboutBrokenRules(t *testing.T) {
	sandbox(t)
	write(t, filepath.Join(os.Getenv("AGENTPULSE_HOME"), security.OverrideDir, "x.toml"), "[[rule", 0o600)
	if got := execute(t, "security", "scan"); !strings.Contains(got, "built-in rules only") {
		t.Errorf("got %q", got)
	}
}
