package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func executeWith(t *testing.T, stdin string, args ...string) (string, error) {
	t.Helper()
	cmd := New()
	out := &strings.Builder{}
	cmd.SetIn(strings.NewReader(stdin))
	cmd.SetOut(out)
	cmd.SetErr(&strings.Builder{})
	cmd.SetArgs(args)
	err := cmd.ExecuteContext(t.Context())
	return out.String(), err
}

func TestSessionsDelete(t *testing.T) {
	reading(t)
	got := execute(t, "sessions", "delete", "aaaa")
	if !strings.Contains(got, "deleted claude_code:aaaaaaaa") || !strings.Contains(got, "1 sessions, 19 events") {
		t.Errorf("%q", got)
	}
	if list := execute(t, "sessions", "list"); strings.Contains(list, "aaaaaaaa") || !strings.Contains(list, "bbbbbbbb") {
		t.Errorf("%s", list)
	}
	for _, args := range [][]string{{"sessions", "delete", "aaaa"}, {"sessions", "delete"}, {"sessions", "delete", ""}} {
		if _, err := executeWith(t, "", args...); err == nil {
			t.Errorf("%q succeeded", args)
		}
	}
}

func TestDataClear(t *testing.T) {
	home := reading(t)
	kept := []string{"config.toml", "key", "rules/mine.toml", "pricing.json"}
	removed := []string{"spool/1.jsonl", "spool/rejected.log", "logs/hook.log", "raw/Stop/1.json"}
	for _, f := range append(append([]string{}, kept...), removed...) {
		write(t, filepath.Join(home, f), "", 0o600)
	}
	exists := func(f string) bool {
		_, err := os.Stat(filepath.Join(home, f))
		return err == nil
	}

	for _, answer := range []string{"", "no\n", "y\n", "YES\n"} {
		out, err := executeWith(t, answer, "data", "clear")
		if err == nil || !strings.Contains(out, "cannot be undone") || !exists(removed[0]) {
			t.Fatalf("answer %q: %v\n%s", answer, err, out)
		}
	}
	out, err := executeWith(t, "yes\n", "data", "clear")
	if err != nil || !strings.Contains(out, "deleted 2 sessions, 20 events") {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, f := range removed {
		if exists(f) {
			t.Errorf("%s remains", f)
		}
	}
	for _, f := range kept {
		if !exists(f) {
			t.Errorf("%s was removed", f)
		}
	}
	// The kept files are empty here; remove them so that commands still run.
	for _, f := range []string{"key", "rules/mine.toml", "pricing.json"} {
		if err := os.Remove(filepath.Join(home, f)); err != nil {
			t.Fatal(err)
		}
	}
	if got := execute(t, "sessions", "list"); got != "no sessions\n" {
		t.Errorf("%q", got)
	}
	if got := execute(t, "data", "clear", "--yes"); !strings.Contains(got, "deleted 0 sessions") {
		t.Errorf("%q", got)
	}
	if got := execute(t, "data", "vacuum"); !strings.Contains(got, "KB -> ") {
		t.Errorf("%q", got)
	}
}
