// Package hook implements the `agentpulse hook` commands that Claude Code runs.
// Nothing here may fail loudly: no stdout, no non-zero exit, no panic.
package hook

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"time"
)

const (
	// Deadline bounds the whole run of a hook command.
	Deadline = 250 * time.Millisecond
	// MaxStdinBytes caps how much of a hook payload is kept.
	MaxStdinBytes = 4 << 20
)

var (
	// eventName restricts hook_event_name to a safe directory name.
	eventName = regexp.MustCompile(`^[A-Za-z0-9_]{1,64}$`)
	execPath  = regexp.MustCompile(`^\d+\.\d+\.\d+$`)
	aiAgent   = regexp.MustCompile(`^claude-code_(\d+)-(\d+)-(\d+)_`)
)

type recording struct {
	ReceivedAt    string  `json:"received_at"`
	ClaudeVersion *string `json:"claude_version"`
	Truncated     bool    `json:"truncated,omitempty"`
	// Payload is the raw JSON object, or a string if stdin was not valid JSON.
	Payload any `json:"payload"`
}

// RunRecord records one hook payload. Failures are logged, never returned.
//
// The recording is NOT redacted. It exists only to collect fixtures for M0.
func RunRecord(stdin io.Reader) {
	home, err := dataDir()
	if err != nil {
		return // nowhere to write or log
	}

	ctx, cancel := context.WithTimeout(context.Background(), Deadline)
	defer cancel()

	done := make(chan error, 1)
	go func() {
		var err error
		defer func() {
			if r := recover(); r != nil {
				// Only the type: a panic value can quote the payload.
				err = fmt.Errorf("panic: %T", r)
			}
			done <- err
		}()
		err = record(stdin, home, time.Now(), os.Getenv)
	}()

	select {
	case err = <-done:
	case <-ctx.Done():
		err = ctx.Err()
	}
	if err != nil {
		logError(ctx, home, err)
	}
}

func record(stdin io.Reader, home string, now time.Time, getenv func(string) string) error {
	data, err := io.ReadAll(io.LimitReader(stdin, MaxStdinBytes+1))
	if err != nil {
		return fmt.Errorf("read stdin: %w", err)
	}

	rec := recording{
		ReceivedAt:    now.UTC().Format(time.RFC3339Nano),
		ClaudeVersion: claudeVersion(getenv),
	}
	if len(data) > MaxStdinBytes {
		data = data[:MaxStdinBytes]
		rec.Truncated = true
	}
	if !rec.Truncated && json.Valid(data) {
		rec.Payload = json.RawMessage(data)
	} else {
		rec.Payload = string(data)
	}

	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(rec); err != nil {
		return fmt.Errorf("encode recording: %w", err)
	}

	dir := filepath.Join(home, "raw", hookEventName(data))
	return writeNew(dir, now.UnixMilli(), out.Bytes())
}

// writeNew atomically writes <dir>/<ms>.json, adding a -N suffix rather than
// overwriting: parallel tool calls can land in the same millisecond.
func writeNew(dir string, ms int64, data []byte) (err error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create raw dir: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*") // mode 0600
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	defer os.Remove(tmp.Name())

	_, werr := tmp.Write(data)
	if err := errors.Join(werr, tmp.Close()); err != nil {
		return fmt.Errorf("write temp file: %w", err)
	}

	base := strconv.FormatInt(ms, 10)
	name := base + ".json"
	for n := 1; n <= 1000; n++ {
		err = os.Link(tmp.Name(), filepath.Join(dir, name))
		if !errors.Is(err, fs.ErrExist) {
			break
		}
		name = fmt.Sprintf("%s-%d.json", base, n)
	}
	if err != nil {
		return fmt.Errorf("link recording: %w", err)
	}
	return nil
}

// hookEventName returns the top-level hook_event_name, or "unknown". It reads
// token by token so that it still works on a truncated payload.
func hookEventName(data []byte) string {
	dec := json.NewDecoder(bytes.NewReader(data))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return "unknown"
	}
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			break
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			break
		}
		if key == "hook_event_name" {
			var name string
			if json.Unmarshal(value, &name) == nil && eventName.MatchString(name) {
				return name
			}
			break
		}
	}
	return "unknown"
}

// claudeVersion guesses the Claude Code version from the environment, or nil.
// Neither variable is documented for hooks.
func claudeVersion(getenv func(string) string) *string {
	if v := filepath.Base(getenv("CLAUDE_CODE_EXECPATH")); execPath.MatchString(v) {
		return &v
	}
	if m := aiAgent.FindStringSubmatch(getenv("AI_AGENT")); m != nil {
		v := m[1] + "." + m[2] + "." + m[3]
		return &v
	}
	return nil
}

func dataDir() (string, error) {
	if dir := os.Getenv("AGENTPULSE_HOME"); dir != "" {
		return dir, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("find home dir: %w", err)
	}
	return filepath.Join(home, ".agentpulse"), nil
}

// logError appends to <home>/logs/hook.log. The error must not carry payload data.
func logError(ctx context.Context, home string, cause error) {
	dir := filepath.Join(home, "logs")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	f, err := os.OpenFile(filepath.Join(dir, "hook.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	slog.New(slog.NewJSONHandler(f, nil)).ErrorContext(ctx, "hook record failed", "error", cause.Error())
}
