package store

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/aptnrg007/AgentPulse/internal/event"
)

const (
	// spoolDir is the spool's name inside the data directory.
	spoolDir = "spool"
	// rejectedFile keeps spool lines that can never be stored.
	rejectedFile = "rejected.log"
	// spoolRotateBytes keeps a file small enough to replay in one hook run.
	spoolRotateBytes = 16 << 10
)

// AppendSpool writes an event to the spool under the data directory, for later
// replay. It needs no database. The envelope must have been through the privacy
// policy.
func AppendSpool(home string, e event.Envelope) error {
	if err := writable(e); err != nil {
		return err
	}
	line, err := json.Marshal(e)
	if err != nil {
		return fmt.Errorf("encode event: %w", err)
	}
	dir := filepath.Join(home, spoolDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create spool dir: %w", err)
	}
	files, err := SpoolFiles(home)
	if err != nil {
		return err
	}
	// Zero-padded so that names sort by age.
	fresh := func() string {
		return filepath.Join(dir, fmt.Sprintf("%016d-%d.jsonl", time.Now().UnixMicro(), os.Getpid()))
	}
	path := fresh()
	if len(files) > 0 {
		newest := files[len(files)-1]
		if info, err := os.Stat(newest); err == nil && info.Size() < spoolRotateBytes {
			path = newest
		}
	}

	for {
		f, err := lockFile(path, os.O_CREATE|os.O_RDWR|os.O_APPEND)
		if errors.Is(err, errRemoved) || errors.Is(err, errLocked) {
			// Being replayed. Never wait: the caller has a deadline.
			path = fresh()
			continue
		}
		if err != nil {
			return err
		}
		if err := errors.Join(appendLine(f, line), f.Close()); err != nil {
			return fmt.Errorf("write spool: %w", err)
		}
		return nil
	}
}

// appendLine adds one line to a locked spool file. A line that was cut short,
// by a crash or a full disk, must not swallow the next one.
func appendLine(f *os.File, line []byte) error {
	info, err := f.Stat()
	if err != nil {
		return fmt.Errorf("stat: %w", err)
	}
	size := info.Size()
	data := append(line, '\n')
	if size > 0 {
		last := make([]byte, 1)
		if _, err := f.ReadAt(last, size-1); err != nil {
			return fmt.Errorf("read: %w", err)
		}
		if last[0] != '\n' {
			data = append([]byte{'\n'}, data...)
		}
	}
	if _, err := f.Write(data); err != nil {
		// Take back whatever part was written.
		return errors.Join(err, f.Truncate(size))
	}
	return nil
}

// SpoolFiles lists the spool files, oldest first.
func SpoolFiles(home string) ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(home, spoolDir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read spool: %w", err)
	}
	var files []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".jsonl") {
			files = append(files, filepath.Join(home, spoolDir, e.Name()))
		}
	}
	slices.Sort(files)
	return files, nil
}

var (
	errRemoved = errors.New("file was removed")
	errLocked  = errors.New("file is locked")
)

// lockFile opens path and takes an exclusive lock on it without waiting.
// Closing unlocks.
func lockFile(path string, flag int) (*os.File, error) {
	f, err := os.OpenFile(path, flag, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open spool file: %w", err)
	}
	fail := func(err error) (*os.File, error) { return nil, errors.Join(err, f.Close()) }
	err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return fail(errLocked)
	}
	if err != nil {
		return fail(fmt.Errorf("lock spool file: %w", err))
	}
	// Whoever held the lock before may have deleted the file we opened.
	opened, err := f.Stat()
	if err != nil {
		return fail(fmt.Errorf("stat spool file: %w", err))
	}
	if current, err := os.Stat(path); err != nil || !os.SameFile(opened, current) {
		return fail(errRemoved)
	}
	return f, nil
}

// RejectedPath is where spool lines that can never be stored are kept.
func RejectedPath(home string) string {
	return filepath.Join(home, spoolDir, rejectedFile)
}

// ReplayResult says what a replay did.
type ReplayResult struct {
	Ingested, Rejected int
}

// ReplaySpool ingests up to maxFiles spool files, oldest first, or all of them
// if maxFiles is 0. A file is deleted once all its events are stored; on a
// failure it is kept, and replaying it again is harmless. Lines that can never
// be stored are set aside.
func (s *Store) ReplaySpool(ctx context.Context, home string, maxFiles int) (ReplayResult, error) {
	var total ReplayResult
	files, err := SpoolFiles(home)
	if err != nil {
		return total, err
	}
	if maxFiles > 0 && len(files) > maxFiles {
		files = files[:maxFiles]
	}
	for _, path := range files {
		if err := s.replayFile(ctx, home, path, &total); err != nil {
			return total, fmt.Errorf("replay %s: %w", filepath.Base(path), err)
		}
	}
	return total, nil
}

func (s *Store) replayFile(ctx context.Context, home, path string, total *ReplayResult) (err error) {
	f, err := lockFile(path, os.O_RDONLY)
	if errors.Is(err, errRemoved) || errors.Is(err, errLocked) || errors.Is(err, fs.ErrNotExist) {
		return nil // another process has it
	}
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()

	var rejected bytes.Buffer
	count := 0
	r := bufio.NewReader(f)
	for {
		line, readErr := r.ReadBytes('\n')
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return fmt.Errorf("read: %w", readErr)
		}
		if len(bytes.TrimSpace(line)) > 0 {
			var e event.Envelope
			err := json.Unmarshal(line, &e)
			if err == nil {
				err = s.Ingest(ctx, e)
				if err != nil && !errors.Is(err, ErrInvalid) {
					return err
				}
			}
			if err == nil {
				total.Ingested++
			} else {
				rejected.Write(bytes.TrimRight(line, "\n"))
				rejected.WriteByte('\n')
				count++
			}
		}
		if readErr != nil {
			break
		}
	}
	if count > 0 {
		if err := appendTo(filepath.Join(home, spoolDir, rejectedFile), rejected.Bytes()); err != nil {
			return err
		}
		total.Rejected += count
	}
	if err := os.Remove(path); err != nil {
		return fmt.Errorf("remove: %w", err)
	}
	return nil
}

func appendTo(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("open %s: %w", filepath.Base(path), err)
	}
	_, werr := f.Write(data)
	if err := errors.Join(werr, f.Close()); err != nil {
		return fmt.Errorf("write %s: %w", filepath.Base(path), err)
	}
	return nil
}
