package claude

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aptnrg007/AgentPulse/internal/golden"
)

const binary = "/opt/agent pulse/bin/agentpulse"

// settingsFile copies a fixture to a temp dir. "missing" copies nothing.
func settingsFile(t *testing.T, name string) (path string, original []byte) {
	t.Helper()
	path = filepath.Join(t.TempDir(), ".claude", "settings.json")
	if name == "missing" {
		return path, nil
	}
	original, err := os.ReadFile(filepath.Join("testdata", "settings", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, original, 0o640); err != nil {
		t.Fatal(err)
	}
	return path, original
}

func apply(t *testing.T, c Change, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Apply(); err != nil {
		t.Fatal(err)
	}
}

// assertInstalled checks that every event has exactly one current handler.
func assertInstalled(t *testing.T, path string) {
	t.Helper()
	got, err := RegisteredHandlers(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range HookEvents {
		if !slices.Equal(got[ev], []string{binary}) {
			t.Errorf("%s: %v", ev, got[ev])
		}
	}
	if len(got) != len(HookEvents) {
		t.Errorf("%d events registered", len(got))
	}
	data, err := os.ReadFile(path)
	if err != nil || !json.Valid(data) {
		t.Fatalf("invalid result: %v\n%s", err, data)
	}
}

func TestInstallAndUninstall(t *testing.T) {
	// restores is false for old_agentpulse: uninstall removes what was ours
	// before install too.
	for name, restores := range map[string]bool{
		"missing": true, "empty": true, "user_hooks": true, "unusual_order": true,
		"minified": true, "crlf": true, "no_final_newline": true, "old_agentpulse": false,
	} {
		t.Run(name, func(t *testing.T) {
			path, original := settingsFile(t, name)

			c, err := PlanInstall(path, binary, "")
			apply(t, c, err)
			assertInstalled(t, path)
			installed, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			golden.Assert(t, filepath.Join("testdata", "settings", name+".golden"), installed)

			again, err := PlanInstall(path, binary, "")
			if err != nil || !again.Empty() {
				t.Errorf("second install is not a no-op: %v\n%s", err, again.After)
			}

			c, err = PlanUninstall(path)
			apply(t, c, err)
			after, err := os.ReadFile(path)
			switch {
			case name == "missing":
				if !errors.Is(err, fs.ErrNotExist) {
					t.Errorf("the created file remains: %q %v", after, err)
				}
				if _, err := os.Stat(path + createdSuffix); !errors.Is(err, fs.ErrNotExist) {
					t.Errorf("the marker remains: %v", err)
				}
				return
			case err != nil:
				t.Fatal(err)
			case restores && string(after) != string(original):
				t.Errorf("not restored:\n got %q\nwant %q", after, original)
			case !restores && strings.Contains(string(after), "agentpulse"):
				t.Errorf("handlers left: %s", after)
			}
			info, err := os.Stat(path)
			if err != nil || info.Mode().Perm() != 0o640 {
				t.Errorf("mode = %v, %v", info.Mode(), err)
			}
		})
	}
}

// Uninstall drops what its removals leave empty. So an event array or a "hooks"
// object that was already empty before install does not come back.
func TestUninstallDropsContainersThatWereAlreadyEmpty(t *testing.T) {
	for in, want := range map[string]string{
		`{"a":1,"hooks":{}}`:                     `{"a":1}`,
		`{"hooks":{"Stop":[]},"a":1}`:            `{"a":1}`,
		`{"hooks":{"Stop":[],"Other":[]},"a":1}`: `{"hooks":{"Other":[]},"a":1}`,
	} {
		installed, err := installHooks([]byte(in), binary)
		if err != nil {
			t.Fatal(err)
		}
		got, err := uninstallHooks(installed)
		if err != nil || string(got) != want {
			t.Errorf("%s -> %s, %v; want %s", in, got, err, want)
		}
	}
}

func TestInstallKeepsUserSettingsOnOwnedHandlers(t *testing.T) {
	path, _ := settingsFile(t, "old_agentpulse")
	c, err := PlanInstall(path, binary, "")
	apply(t, c, err)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"timeout": 30`) || strings.Contains(string(data), "record") ||
		strings.Contains(string(data), "/older/") {
		t.Errorf("got %s", data)
	}
}

func TestUninstallKeepsWhatTheUserAddedAfterwards(t *testing.T) {
	path, _ := settingsFile(t, "missing")
	c, err := PlanInstall(path, binary, "")
	apply(t, c, err)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	edited := strings.Replace(string(data), "{\n", "{\n  \"model\": \"opus\",\n", 1)
	edited = strings.Replace(edited, "\"Stop\": [\n", "\"Stop\": [\n      {\"hooks\": [{\"type\": \"command\", \"command\": \"mine\"}]},\n", 1)
	if err := os.WriteFile(path, []byte(edited), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err = PlanUninstall(path)
	apply(t, c, err)
	got, err := os.ReadFile(path) // the file is kept although install created it
	if err != nil {
		t.Fatal(err)
	}
	want := "{\n  \"model\": \"opus\",\n  \"hooks\": {\n    \"Stop\": [\n      {\"hooks\": [{\"type\": \"command\", \"command\": \"mine\"}]}\n    ]\n  }\n}\n"
	if string(got) != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

func TestRefusals(t *testing.T) {
	for name, content := range map[string]string{
		"malformed":     "",
		"empty file":    " ",
		"not an object": "[]",
		"duplicate key": `{"hooks":{},"hooks":{}}`,
		"hooks array":   `{"hooks":[]}`,
		"event object":  `{"hooks":{"Stop":{}}}`,
		"comment":       "{\n // no\n}",
	} {
		t.Run(name, func(t *testing.T) {
			path, original := settingsFile(t, "malformed")
			if content != "" {
				original = []byte(content)
				if err := os.WriteFile(path, original, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := PlanInstall(path, binary, ""); err == nil {
				t.Error("install accepted it")
			}
			if _, err := PlanUninstall(path); err == nil {
				t.Error("uninstall accepted it")
			}
			if got, _ := os.ReadFile(path); string(got) != string(original) {
				t.Errorf("file changed: %q", got)
			}
		})
	}
	if _, err := PlanInstall(filepath.Join(t.TempDir(), "s.json"), "/tmp/other-name", ""); err == nil {
		t.Error("accepted a binary that uninstall would not recognise")
	}
}

func TestApplyRefusesAChangedFile(t *testing.T) {
	path, _ := settingsFile(t, "user_hooks")
	c, err := PlanInstall(path, binary, "")
	if err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(path, later, later); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Apply(); err == nil || !strings.Contains(err.Error(), "changed while") {
		t.Fatalf("err = %v", err)
	}
	if got, _ := RegisteredHandlers(path); len(got) != 0 {
		t.Error("wrote anyway")
	}
	left, err := filepath.Glob(filepath.Join(filepath.Dir(path), ".agentpulse-tmp-*"))
	if err != nil || len(left) != 0 {
		t.Errorf("temp files left: %v %v", left, err)
	}
}

func TestBackups(t *testing.T) {
	path, original := settingsFile(t, "user_hooks")
	var first string
	for range 4 {
		c, err := PlanInstall(path, binary, "")
		if err != nil {
			t.Fatal(err)
		}
		backup, err := c.Apply()
		if err != nil {
			t.Fatal(err)
		}
		if first == "" {
			first = backup
			if got, err := os.ReadFile(backup); err != nil || string(got) != string(original) {
				t.Fatalf("backup = %q, %v", got, err)
			}
		}
		c, err = PlanUninstall(path)
		apply(t, c, err)
	}
	left, err := filepath.Glob(path + backupInfix + "*")
	if err != nil || len(left) != keptBackups {
		t.Errorf("%d backups, %v; want %d", len(left), err, keptBackups)
	}
	if slices.Contains(left, first) {
		t.Error("the oldest backup was not the one pruned")
	}
}

func TestSymlinkedSettingsStayALink(t *testing.T) {
	target, _ := settingsFile(t, "user_hooks")
	link := filepath.Join(t.TempDir(), "settings.json")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	c, err := PlanInstall(link, binary, "")
	apply(t, c, err)
	info, err := os.Lstat(link)
	if err != nil || info.Mode()&fs.ModeSymlink == 0 {
		t.Fatalf("link replaced: %v %v", info, err)
	}
	assertInstalled(t, target)
}

func TestUnifiedDiff(t *testing.T) {
	numbered := func(lines ...string) []byte { return []byte(strings.Join(lines, "\n") + "\n") }
	for _, tt := range []struct {
		name          string
		before, after []byte
		want          string
	}{
		{"same", []byte("a\n"), []byte("a\n"), ""},
		{"new file", nil, []byte("a\n"), "--- f\n+++ f\n@@ -0,0 +1,1 @@\n+a\n"},
		{"one line", []byte("{}"), []byte("{\n}\n"),
			"--- f\n+++ f\n@@ -1,1 +1,2 @@\n-{}\n\\ No newline at end of file\n+{\n+}\n"},
		{"two hunks", numbered("1", "2", "3", "4", "5", "6", "7", "8", "9", "10", "11", "12"),
			numbered("1", "x", "3", "4", "5", "6", "7", "8", "9", "10", "11", "y"),
			"--- f\n+++ f\n@@ -1,5 +1,5 @@\n 1\n-2\n+x\n 3\n 4\n 5\n@@ -9,4 +9,4 @@\n 9\n 10\n 11\n-12\n+y\n"},
	} {
		if got := UnifiedDiff("f", tt.before, tt.after); got != tt.want {
			t.Errorf("%s:\n got %q\nwant %q", tt.name, got, tt.want)
		}
	}
}

func FuzzSettingsRoundTrip(f *testing.F) {
	for _, name := range []string{"empty", "user_hooks", "unusual_order", "minified", "crlf", "no_final_newline"} {
		data, err := os.ReadFile(filepath.Join("testdata", "settings", name+".json"))
		if err != nil {
			f.Fatal(err)
		}
		f.Add(data)
	}
	f.Fuzz(func(t *testing.T, original []byte) {
		root, err := load(original)
		if err != nil || len(ownedHandlers(original, root)) > 0 {
			return
		}
		installed, err := installHooks(original, binary)
		if err != nil {
			t.Fatalf("install %q: %v", original, err)
		}
		if _, err := load(installed); err != nil {
			t.Fatalf("install of %q gave %q: %v", original, installed, err)
		}
		removed, err := uninstallHooks(installed)
		if err != nil {
			t.Fatalf("uninstall: %v", err)
		}
		if _, err := load(removed); err != nil {
			t.Fatalf("uninstall of %q gave %q: %v", original, removed, err)
		}
		// Byte equality is promised when nothing of "hooks" was already empty,
		// since uninstall drops what its removals leave empty. What must always
		// hold is that every other setting keeps its bytes.
		after, _ := load(removed)
		for _, m := range root.members {
			if m.key == "hooks" {
				continue
			}
			got := after.child(m.key)
			if got == nil || string(removed[got.start:got.end]) != string(original[m.value.start:m.value.end]) {
				t.Fatalf("setting %q changed: %q -> %q", m.key, original, removed)
			}
		}
	})
}
