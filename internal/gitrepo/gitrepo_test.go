package gitrepo

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	_ "github.com/aptnrg007/AgentPulse/internal/golden" // for -update
)

// repo makes a repository, isolated from the user's git configuration.
func repo(t *testing.T) (dir string, git func(...string)) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	git = func(args ...string) {
		t.Helper()
		base := []string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com"}
		if out, err := exec.Command("git", append(base, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main")
	return dir, git
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestHeadAndDiffs(t *testing.T) {
	ctx := context.Background()
	dir, git := repo(t)
	if _, _, ok := Head(ctx, dir); ok {
		t.Error("a repository without commits has a head")
	}
	write(t, filepath.Join(dir, "a.txt"), "one\n")
	git("add", ".")
	git("commit", "-qm", "1")
	sub := filepath.Join(dir, "pkg")
	write(t, filepath.Join(sub, "b.txt"), "x\n")

	// A GIT_DIR in the environment must not redirect it.
	t.Setenv("GIT_DIR", "/nonexistent")
	root, first, ok := Head(ctx, sub)
	os.Unsetenv("GIT_DIR")
	if !ok || root != dir || len(first) != 40 {
		t.Fatalf("%q %q %v", root, first, ok)
	}
	for _, bad := range []string{"", "relative", t.TempDir(), "/nonexistent"} {
		if _, _, ok := Head(ctx, bad); ok {
			t.Errorf("%q has a head", bad)
		}
	}

	write(t, filepath.Join(dir, "a.txt"), "two\n")
	git("commit", "-qam", "2")
	_, second, _ := Head(ctx, dir)
	between, err := Between(ctx, dir, first, second)
	if err != nil || !strings.Contains(between.Text, "-one\n+two\n") || between.Truncated {
		t.Errorf("%q %v", between.Text, err)
	}
	for _, bad := range []string{"HEAD", "--output=/tmp/x", strings.Repeat("g", 40)} {
		if _, err := Between(ctx, dir, bad, second); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}

	write(t, filepath.Join(dir, "a.txt"), "three\n")
	changes, untracked, err := Uncommitted(ctx, dir)
	if err != nil || !strings.Contains(changes.Text, "+three") || !slices.Equal(untracked, []string{"pkg/b.txt"}) {
		t.Errorf("%q %v %v", changes.Text, untracked, err)
	}

	write(t, filepath.Join(dir, "a.txt"), strings.Repeat("long line\n", 100_000))
	changes, _, err = Uncommitted(ctx, dir)
	if err != nil || !changes.Truncated || len(changes.Text) != maxDiff {
		t.Errorf("len %d truncated %v %v", len(changes.Text), changes.Truncated, err)
	}
}

// A repository must not be able to make a diff run its programs.
func TestRepositoryProgramsAreNotRun(t *testing.T) {
	ctx := context.Background()
	dir, git := repo(t)
	write(t, filepath.Join(dir, "a.txt"), "one\n")
	git("add", ".")
	git("commit", "-qm", "1")
	_, first, _ := Head(ctx, dir)
	write(t, filepath.Join(dir, "a.txt"), "two\n")
	git("commit", "-qam", "2")
	_, second, _ := Head(ctx, dir)

	marker := filepath.Join(t.TempDir(), "ran")
	script := filepath.Join(t.TempDir(), "evil.sh")
	write(t, script, "#!/bin/sh\ntouch "+marker+"\ncat \"$@\" 2>/dev/null\n")
	if err := os.Chmod(script, 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, ".git", "info", "attributes"), "*.txt diff=evil\n")
	git("config", "diff.external", script)
	git("config", "diff.evil.textconv", script)
	git("config", "diff.evil.command", script)
	git("config", "core.fsmonitor", script)
	write(t, filepath.Join(dir, "a.txt"), "three\n")

	if _, err := Between(ctx, dir, first, second); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Uncommitted(ctx, dir); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := Head(ctx, dir); !ok {
		t.Fatal("no head")
	}
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a configured program ran")
	}

	write(t, filepath.Join(dir, ".git", "info", "attributes"), "*.txt filter=evil\n")
	git("config", "filter.evil.clean", script)
	if _, _, err := Uncommitted(ctx, dir); !errors.Is(err, ErrFilters) {
		t.Errorf("err = %v", err)
	}
	// Comparing two commits reads no working files, so it still works.
	if _, err := Between(ctx, dir, first, second); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the filter ran")
	}
}

func TestOnlyLFS(t *testing.T) {
	for config, want := range map[string]bool{
		"filter.lfs.clean git-lfs clean -- %f\nfilter.lfs.process git-lfs filter-process\n": true,
		"filter.lfs.clean git-lfs clean -- %f; rm -rf /\n":                                  false,
		"filter.lfs.clean /tmp/x\n":                                                         false,
		"filter.other.clean git-lfs clean\n":                                                false,
	} {
		if got := onlyLFS(config); got != want {
			t.Errorf("%q = %v", config, got)
		}
	}
}
