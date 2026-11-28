package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aptnrg007/AgentPulse/internal/store"
)

type fixture struct {
	path    string
	Payload json.RawMessage `json:"payload"`
}

func fixtures(t *testing.T) []fixture {
	t.Helper()
	paths, err := filepath.Glob("../../internal/provider/claude/testdata/[0-9]*/*/*.json")
	if err != nil {
		t.Fatal(err)
	}
	var out []fixture
	for _, path := range paths {
		if strings.HasSuffix(path, ".golden.json") {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		f := fixture{path: path}
		if err := json.Unmarshal(data, &f); err != nil {
			t.Fatal(err)
		}
		out = append(out, f)
	}
	if len(out) == 0 {
		t.Fatal("no fixtures")
	}
	return out
}

// TestHookBinary feeds every fixture through the real binary.
func TestHookBinary(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "agentpulse")
	build := exec.Command("go", "build", "-o", bin, ".")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	secrets := []string{"AKIA" + "IOSFODNN7EXAMPLE", "ghp_" + "FAKE00000000000000000000000000000000",
		"BEGIN RSA " + "PRIVATE KEY"}

	// With capture on, content is stored, so redaction is what keeps it safe.
	for name, capture := range map[string]string{
		"default": "", "capture all": "[capture]\nprompts = true\ntool_inputs = true\n",
	} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			config := capture + "[hook]\ndeadline_ms = 5000\n"
			if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(config), 0o600); err != nil {
				t.Fatal(err)
			}
			hook := func(payload []byte) {
				t.Helper()
				cmd := exec.Command(bin, "hook", "claude")
				cmd.Env = append(os.Environ(), "AGENTPULSE_HOME="+home)
				cmd.Stdin = bytes.NewReader(payload)
				var stdout, stderr bytes.Buffer
				cmd.Stdout, cmd.Stderr = &stdout, &stderr
				if err := cmd.Run(); err != nil || stdout.Len() != 0 || stderr.Len() != 0 {
					t.Fatalf("err %v, stdout %q, stderr %q", err, &stdout, &stderr)
				}
			}
			count := func() int {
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
				return len(list)
			}

			all := fixtures(t)
			half := len(all) / 2
			for _, f := range all[:half] {
				hook(f.Payload)
			}

			// A read-only database: events go to the spool.
			if os.Geteuid() == 0 {
				t.Skip("root ignores file permissions")
			}
			dbFile := filepath.Join(home, store.DBFile)
			if err := os.Chmod(dbFile, 0o400); err != nil {
				t.Fatal(err)
			}
			for _, f := range all[half:] {
				hook(f.Payload)
			}
			spool, err := store.SpoolFiles(home)
			if err != nil || len(spool) == 0 {
				t.Fatalf("nothing spooled: %v %v", spool, err)
			}
			scan(t, home, secrets) // while the spool is full
			if err := os.Chmod(dbFile, 0o600); err != nil {
				t.Fatal(err)
			}

			// Each run replays one file. Sending an already stored tool event
			// again adds nothing, since its ID comes from the tool_use_id.
			var again []byte
			for _, f := range all[:half] {
				if strings.Contains(f.path, "/PostToolUse/") {
					again = f.Payload
				}
			}
			if again == nil {
				t.Fatal("no tool fixture in the first half")
			}
			for i := 0; len(spool) > 0; i++ {
				if i > 100 {
					t.Fatalf("spool never drained: %v", spool)
				}
				hook(again)
				if spool, err = store.SpoolFiles(home); err != nil {
					t.Fatal(err)
				}
			}
			if got := count(); got != len(all) {
				t.Errorf("events = %d, want one per fixture, %d", got, len(all))
			}
			scan(t, home, secrets)
			hook([]byte("garbage"))
			hook(nil)
		})
	}
}

// scan fails if any secret appears in the database, spool or logs.
func scan(t *testing.T, home string, secrets []string) {
	t.Helper()
	files := 0
	err := filepath.WalkDir(home, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files++
		for _, s := range secrets {
			// The PEM marker survives only as part of the redaction marker.
			if bytes.Contains(data, []byte(s)) {
				t.Errorf("%s contains %q", path, s)
			}
		}
		return nil
	})
	if err != nil || files < 2 {
		t.Fatalf("scanned %d files: %v", files, err)
	}
}
