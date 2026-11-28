package server

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/aptnrg007/AgentPulse/internal/gitrepo"
)

func TestDiffEndpoint(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	db, get, _ := apiServer(t)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) {
		t.Helper()
		base := []string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com"}
		if out, err := exec.Command("git", append(base, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	head := func() string {
		t.Helper()
		_, commit, ok := gitrepo.Head(context.Background(), dir)
		if !ok {
			t.Fatal("no head")
		}
		return commit
	}
	key := "AKIA" + "IOSFODNN7EXAMPLE"

	git("init", "-q")
	write("app.go", "package app\n")
	write(".env", "PLAIN=not-a-detectable-value\n")
	git("add", "-f", ".")
	git("commit", "-qm", "1")
	start := head()
	write("app.go", "package app\n\nconst key = \""+key+"\"\n")
	write(".env", "PLAIN=changed-sensitive-value\n")
	git("commit", "-qam", "2")
	end := head()
	write("app.go", "package app // uncommitted\n")
	write("new.txt", "untracked contents\n")

	record := func(hook, commit string, offset int) {
		hookWith(t, db, "git", offset, `"hook_event_name":"`+hook+`"`, map[string]any{"git_root": dir, "git_head": commit})
	}
	record("SessionStart", start, 0)
	record("Stop", end, 1)

	var got diffResponse
	if code := get("/api/sessions/git/diff", &got); code != 200 || got.Reason != "" || got.Committed == nil || got.Working == nil {
		t.Fatalf("%d %+v", code, got)
	}
	all := got.Committed.Text + got.Working.Text
	for _, want := range []string{"+const key = \"AKIA…[REDACTED:secret.aws_access_key]", "+package app // uncommitted"} {
		if !strings.Contains(all, want) {
			t.Errorf("missing %q in:\n%s", want, all)
		}
	}
	for _, leak := range []string{key, "changed-sensitive-value", "not-a-detectable-value", "untracked contents"} {
		if strings.Contains(all, leak) {
			t.Errorf("%q shown:\n%s", leak, all)
		}
	}
	if !slices.Equal(got.Omitted, []string{".env"}) || !slices.Equal(got.Untracked, []string{"new.txt"}) {
		t.Errorf("omitted %v untracked %v", got.Omitted, got.Untracked)
	}

	// A session with nothing recorded, and one whose repository has gone.
	var none diffResponse
	get("/api/sessions/aaa/diff", &none)
	if none.Reason == "" || none.Committed != nil {
		t.Errorf("%+v", none)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	var gone diffResponse
	get("/api/sessions/git/diff", &gone)
	if !strings.Contains(gone.Reason, "no longer") {
		t.Errorf("%+v", gone)
	}
}

func TestRedactDiff(t *testing.T) {
	section := func(name, body string) string {
		return "diff --git a/" + name + " b/" + name + "\n--- a/" + name + "\n+++ b/" + name + "\n@@ -1 +1 @@\n" + body
	}
	sensitive := func(f string) bool { return strings.HasSuffix(f, ".env") }
	renamed := "diff --git a/old b/new\nrename from prod.env\nrename to new\n"
	quoted := "diff --git \"a/x\\ty.env\" \"b/x\\ty.env\"\n+hidden\n"
	text := section("a.go", "+ok\n") + section("dir/prod.env", "+hidden\n") + renamed + quoted + section("b c.txt", "+fine\n")
	got, omitted := redactDiff(text, sensitive)
	if got != section("a.go", "+ok\n")+section("b c.txt", "+fine\n") {
		t.Errorf("got %q", got)
	}
	if !slices.Equal(omitted, []string{"dir/prod.env", "prod.env", "a file with an unusual name"}) {
		t.Errorf("omitted %q", omitted)
	}
	if got, _ := redactDiff("", sensitive); got != "" {
		t.Errorf("empty gave %q", got)
	}
}
