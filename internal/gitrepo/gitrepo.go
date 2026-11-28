// Package gitrepo reads git repositories that sessions worked in. It never
// changes one, and avoids running programs that a repository's configuration
// names.
package gitrepo

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var commitID = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)

// limited collects at most max bytes and drops the rest.
type limited struct {
	buf       bytes.Buffer
	max       int
	truncated bool
}

func (l *limited) Write(p []byte) (int, error) {
	if room := l.max - l.buf.Len(); len(p) > room {
		l.truncated = true
		l.buf.Write(p[:room])
	} else {
		l.buf.Write(p)
	}
	return len(p), nil
}

// run executes git in dir and returns up to max bytes of its output.
func run(ctx context.Context, dir string, max int, args ...string) (string, bool, error) {
	// No filesystem monitor, hooks or pager, and no optional locks that would
	// get in the way of the user's own git.
	base := []string{"-C", dir, "-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null",
		"-c", "core.pager=cat", "-c", "core.quotePath=false", "--no-optional-locks"}
	cmd := exec.CommandContext(ctx, "git", append(base, args...)...)
	for _, kv := range os.Environ() {
		// A caller's GIT_DIR and the like would point git somewhere else.
		if !strings.HasPrefix(kv, "GIT_") {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	out := &limited{max: max}
	cmd.Stdout = out
	cmd.WaitDelay = 20 * time.Millisecond
	if err := cmd.Run(); err != nil {
		return "", false, fmt.Errorf("git %s: %w", args[0], err)
	}
	return out.buf.String(), out.truncated, nil
}

// Head returns the root of the repository containing dir and its current
// commit. It reports false outside a repository, before the first commit, or if
// git does not answer in time.
func Head(ctx context.Context, dir string) (root, commit string, ok bool) {
	if !filepath.IsAbs(dir) {
		return "", "", false
	}
	out, _, err := run(ctx, dir, 8<<10, "rev-parse", "--show-toplevel", "HEAD")
	if err != nil {
		return "", "", false
	}
	root, commit, found := strings.Cut(strings.TrimRight(out, "\n"), "\n")
	if !found || !filepath.IsAbs(root) || !commitID.MatchString(commit) {
		return "", "", false
	}
	return root, commit, true
}

// Part is a diff, possibly cut short.
type Part struct {
	Text      string
	Truncated bool
}

// maxDiff bounds one diff.
const maxDiff = 512 << 10

func diff(ctx context.Context, root string, revisions ...string) (Part, error) {
	args := append([]string{"diff", "--no-ext-diff", "--no-textconv", "--no-color", "--submodule=short",
		"--ignore-submodules=dirty", "--src-prefix=a/", "--dst-prefix=b/"}, revisions...)
	text, truncated, err := run(ctx, root, maxDiff, append(args, "--")...)
	return Part{text, truncated}, err
}

// Between is what changed from one commit to another.
func Between(ctx context.Context, root, from, to string) (Part, error) {
	if !commitID.MatchString(from) || !commitID.MatchString(to) {
		return Part{}, errors.New("not a commit ID")
	}
	return diff(ctx, root, from, to)
}

// ErrFilters means the repository configures programs that comparing the
// working tree would run.
var ErrFilters = errors.New("this repository configures filter programs, so its working tree is not compared")

// Uncommitted is the working tree and index against HEAD, and the names of
// untracked files.
func Uncommitted(ctx context.Context, root string) (changes Part, untracked []string, err error) {
	// Exit status 1 means nothing matched.
	found, _, err := run(ctx, root, 8<<10, "config", "--includes", "--get-regexp", `^filter\..*\.(clean|process)$`)
	var exit *exec.ExitError
	switch {
	case err == nil:
		if onlyLFS(found) {
			break
		}
		return Part{}, nil, ErrFilters
	case !errors.As(err, &exit) || exit.ExitCode() != 1:
		return Part{}, nil, err
	}
	if changes, err = diff(ctx, root, "HEAD"); err != nil {
		return Part{}, nil, err
	}
	names, _, err := run(ctx, root, 64<<10, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return Part{}, nil, err
	}
	for _, n := range strings.Split(names, "\x00") {
		if n != "" {
			untracked = append(untracked, n)
		}
	}
	return changes, untracked, nil
}

// onlyLFS reports that every configured filter is git-lfs, which the user
// installed globally and which only hashes files.
func onlyLFS(config string) bool {
	for _, line := range strings.Split(strings.TrimSpace(config), "\n") {
		key, value, _ := strings.Cut(line, " ")
		if !strings.HasPrefix(key, "filter.lfs.") || !strings.HasPrefix(value, "git-lfs ") ||
			strings.ContainsAny(value, ";&|`$<>") {
			return false
		}
	}
	return true
}
