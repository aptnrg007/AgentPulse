package settings

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Change is a pending edit of a settings file.
type Change struct {
	Path          string
	Before, After []byte
	// Creates and Deletes say that the file appears or disappears.
	Creates, Deletes bool
	// Marks are files kept beside the target, updated once the edit is made.
	Marks []Mark

	target string // Path with symlinks resolved
	info   fs.FileInfo
}

// Mark is a file named <target><Suffix> that remembers what an edit added. Nil
// Data removes it.
type Mark struct {
	Suffix string
	Data   []byte
}

// Empty reports that there is nothing to do.
func (c Change) Empty() bool { return !c.Creates && !c.Deletes && bytes.Equal(c.Before, c.After) }

// Target is the file that is edited: Path with symlinks resolved.
func (c Change) Target() string { return c.target }

const (
	// BackupInfix comes between a file's name and a backup's timestamp.
	BackupInfix = ".agentpulse-bak."
	// KeptBackups is how many backups of a file are kept.
	KeptBackups = 5
	// CreatedSuffix marks a settings file that install created, so that
	// uninstall can delete it again.
	CreatedSuffix = ".agentpulse-created"
)

// Read starts a change of the file at path, and reports whether it exists.
func Read(path string) (Change, bool, error) {
	c := Change{Path: path, target: path}
	// Edit what a symlink points to, rather than replace the link.
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		c.target = resolved
	} else if !errors.Is(err, fs.ErrNotExist) {
		return c, false, fmt.Errorf("resolve %s: %w", path, err)
	}
	info, err := os.Stat(c.target)
	if errors.Is(err, fs.ErrNotExist) {
		return c, false, nil
	}
	if err != nil {
		return c, false, fmt.Errorf("stat %s: %w", path, err)
	}
	c.info = info
	if c.Before, err = os.ReadFile(c.target); err != nil {
		return c, false, fmt.Errorf("read %s: %w", path, err)
	}
	return c, true, nil
}

// Apply backs the file up and writes the change atomically, then reads it back.
// It refuses if the file changed since it was planned. It returns the backup's
// path, if one was made.
func (c Change) Apply() (string, error) {
	if c.Empty() {
		return "", nil
	}
	if err := os.MkdirAll(filepath.Dir(c.target), 0o700); err != nil {
		return "", fmt.Errorf("create directory: %w", err)
	}
	mode := fs.FileMode(0o600)
	backup := ""
	if c.info != nil {
		mode = c.info.Mode().Perm()
		var err error
		if backup, err = writeBackup(c.target, c.Before, mode); err != nil {
			return "", err
		}
	}
	if c.Deletes {
		if err := c.unchanged(); err != nil {
			return backup, err
		}
		if err := errors.Join(os.Remove(c.target), os.Remove(c.target+CreatedSuffix)); err != nil {
			return backup, fmt.Errorf("delete %s: %w", c.Path, err)
		}
		return backup, c.saveMarks()
	}

	tmp, err := os.CreateTemp(filepath.Dir(c.target), ".agentpulse-tmp-*")
	if err != nil {
		return backup, fmt.Errorf("create temp file: %w", err)
	}
	defer os.Remove(tmp.Name()) // fails harmlessly once renamed
	_, werr := tmp.Write(c.After)
	if err := errors.Join(werr, tmp.Chmod(mode), tmp.Sync(), tmp.Close()); err != nil {
		return backup, fmt.Errorf("write temp file: %w", err)
	}
	// Checked as late as possible.
	if err := c.unchanged(); err != nil {
		return backup, err
	}
	if err := os.Rename(tmp.Name(), c.target); err != nil {
		return backup, fmt.Errorf("replace %s: %w", c.Path, err)
	}

	written, err := os.ReadFile(c.target)
	if err != nil {
		return backup, fmt.Errorf("verify %s: %w", c.Path, err)
	}
	if !bytes.Equal(written, c.After) {
		return backup, fmt.Errorf("verify %s: contents differ from what was written; backup at %s", c.Path, backup)
	}
	if c.Creates {
		if err := os.WriteFile(c.target+CreatedSuffix, nil, 0o600); err != nil {
			return backup, fmt.Errorf("mark %s as created: %w", c.Path, err)
		}
	}
	return backup, c.saveMarks()
}

func (c Change) saveMarks() error {
	for _, m := range c.Marks {
		path := c.target + m.Suffix
		if m.Data == nil {
			if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return fmt.Errorf("remove %s: %w", path, err)
			}
		} else if err := os.WriteFile(path, m.Data, 0o600); err != nil {
			return fmt.Errorf("write %s: %w", path, err)
		}
	}
	return nil
}

func (c Change) unchanged() error {
	info, err := os.Stat(c.target)
	switch {
	case c.info == nil && errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return fmt.Errorf("stat %s: %w", c.Path, err)
	case c.info == nil || !info.ModTime().Equal(c.info.ModTime()) || info.Size() != c.info.Size():
		return fmt.Errorf("%s changed while it was being edited; run the command again", c.Path)
	}
	return nil
}

// writeBackup saves data beside path and prunes all but the newest backups.
func writeBackup(path string, data []byte, mode fs.FileMode) (string, error) {
	var backup string
	for stamp := time.Now().Unix(); ; stamp++ {
		backup = path + BackupInfix + strconv.FormatInt(stamp, 10)
		f, err := os.OpenFile(backup, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
		if errors.Is(err, fs.ErrExist) {
			continue // never overwrite an earlier backup
		}
		if err != nil {
			return "", fmt.Errorf("create backup: %w", err)
		}
		_, werr := f.Write(data)
		if err := errors.Join(werr, f.Close()); err != nil {
			return "", fmt.Errorf("write backup: %w", err)
		}
		break
	}

	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		return "", fmt.Errorf("list backups: %w", err)
	}
	var stamps []int64
	prefix := filepath.Base(path) + BackupInfix
	for _, e := range entries {
		if rest, ok := strings.CutPrefix(e.Name(), prefix); ok {
			if n, err := strconv.ParseInt(rest, 10, 64); err == nil {
				stamps = append(stamps, n)
			}
		}
	}
	slices.Sort(stamps)
	for _, n := range stamps[:max(0, len(stamps)-KeptBackups)] {
		if err := os.Remove(path + BackupInfix + strconv.FormatInt(n, 10)); err != nil {
			return "", fmt.Errorf("prune backups: %w", err)
		}
	}
	return backup, nil
}
