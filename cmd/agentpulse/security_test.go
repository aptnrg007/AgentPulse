package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/aptnrg007/AgentPulse/internal/store"
)

// TestSecurityAcceptance is M3's criterion, through the real binary: a session
// that reads a planted .env and force pushes to main yields those findings,
// with no raw secret on disk, and the same strings written into a fixture file
// stay informational.
func TestSecurityAcceptance(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "agentpulse")
	build := exec.Command("go", "build", "-o", bin, ".")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	awsKey := "AKIA" + "IOSFODNN7EXAMPLE"
	dbPassword := "Zq8vLm2R" + "t9xKp4Wn"
	dotenv := "AWS_ACCESS_KEY_ID=" + awsKey + "\nDB_PASSWORD=" + dbPassword + "\n"
	const push = "git push --force origin main"

	for _, spooled := range []bool{false, true} {
		t.Run(map[bool]string{false: "stored directly", true: "through the spool"}[spooled], func(t *testing.T) {
			home := t.TempDir()
			config := "[hook]\ndeadline_ms = 5000\n[capture]\nprompts = true\ntool_inputs = true\n"
			if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(config), 0o600); err != nil {
				t.Fatal(err)
			}
			dbFile := filepath.Join(home, store.DBFile)
			if spooled { // a directory where the database belongs
				if err := os.Mkdir(dbFile, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			hook := func(fields map[string]any) {
				t.Helper()
				fields["session_id"], fields["cwd"] = "s1", "/w/app"
				payload, err := json.Marshal(fields)
				if err != nil {
					t.Fatal(err)
				}
				cmd := exec.Command(bin, "hook", "claude")
				cmd.Env = append(os.Environ(), "AGENTPULSE_HOME="+home)
				cmd.Stdin = bytes.NewReader(payload)
				if out, err := cmd.CombinedOutput(); err != nil || len(out) != 0 {
					t.Fatalf("%v %q", err, out)
				}
			}
			call := func(id, tool string, input map[string]any, response any) {
				hook(map[string]any{"hook_event_name": "PreToolUse", "tool_name": tool, "tool_use_id": id, "tool_input": input})
				hook(map[string]any{"hook_event_name": "PostToolUse", "tool_name": tool, "tool_use_id": id, "tool_input": input, "tool_response": response})
			}
			call("t1", "Read", map[string]any{"file_path": "/w/app/.env"},
				map[string]any{"file": map[string]any{"content": dotenv}})
			call("t2", "Bash", map[string]any{"command": push}, map[string]any{"stdout": ""})
			call("t3", "Write", map[string]any{"file_path": "/w/app/testdata/fixture.sh",
				"content": push + "\n" + dotenv}, map[string]any{"content": dotenv})

			if spooled {
				scan(t, home, []string{awsKey, dbPassword})
				if err := os.Remove(dbFile); err != nil {
					t.Fatal(err)
				}
			}
			db, err := store.Open(context.Background(), dbFile)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if _, err := db.ReplaySpool(context.Background(), home, 0); err != nil {
				t.Fatal(err)
			}
			findings, err := db.ListFindings(context.Background(), store.FindingFilter{})
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, f := range findings {
				got = append(got, f.Tool+" "+f.Rule+" "+f.Severity)
				if strings.Contains(f.Evidence, awsKey) || strings.Contains(f.Evidence, dbPassword) {
					t.Errorf("secret in evidence: %q", f.Evidence)
				}
			}
			slices.Sort(got)
			want := []string{
				"Bash cmd.git_force_push_main high",
				"Read file.env medium",
				"Read secret.assignment medium",
				"Read secret.exposed high",
				"Write cmd.git_force_push_main info",
				"Write secret.assignment info",
				"Write secret.exposed info",
			}
			if !slices.Equal(got, want) {
				t.Errorf("findings:\n got %q\nwant %q", got, want)
			}
			scan(t, home, []string{awsKey, dbPassword})
		})
	}
}
