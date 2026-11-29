package hook

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/aptnrg007/AgentPulse/internal/config"
	"github.com/aptnrg007/AgentPulse/internal/privacy"
)

// recordable are the providers whose payloads can be recorded.
var recordable = []string{"claude", "codex", "antigravity", "grok"}

var (
	// safeName keeps an event name usable as a directory name.
	safeName = regexp.MustCompile(`^[A-Za-z0-9_]{1,64}$`)
	// agentEnv selects the environment variables that belong to an agent.
	agentEnv = regexp.MustCompile(`^(CLAUDE|CODEX|GROK|GEMINI|ANTIGRAVITY|AGY|AI_AGENT)`)
)

type recording struct {
	ReceivedAt string `json:"received_at"`
	Provider   string `json:"provider"`
	// Event is what the registration said, which some payloads do not.
	Event string `json:"event,omitempty"`
	// Env names the agent's environment variables. Values are kept only for
	// those that name the hook event.
	Env       []string `json:"env"`
	Truncated bool     `json:"truncated,omitempty"`
	Redacted  int      `json:"redacted"`
	// Payload is the redacted JSON, or a redacted string if it was not JSON.
	Payload any `json:"payload"`
}

// Record saves one hook payload under <home>/raw/<provider>/<event>/, to learn
// what an agent really sends and to make test fixtures. Every string is
// redacted before it is written. Unlike `hook <provider>` it keeps prompts and
// output, so use it only in a throwaway project.
//
// args may hold --event NAME and --reply JSON. The reply is written to stdout
// whatever happens, since some agents require one.
func Record(ctx context.Context, provider string, args []string, stdin io.Reader, stdout io.Writer) {
	event, reply := "", ""
	for i := 0; i+1 < len(args); i += 2 {
		switch args[i] {
		case "--event":
			event = args[i+1]
		case "--reply":
			reply = args[i+1]
		}
	}
	defer func() {
		_ = recover() // never fail, and never print more than the reply
		if reply != "" {
			_, _ = io.WriteString(stdout, reply)
		}
	}()
	home, err := config.Home()
	if err != nil || !slices.Contains(recordable, provider) {
		return
	}
	logger, closeLog := newLogger(home, "info")
	defer closeLog()

	ctx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		var err error
		defer func() {
			if r := recover(); r != nil {
				err = fmt.Errorf("panic: %T", r)
			}
			done <- err
		}()
		err = record(home, provider, event, stdin, os.Environ(), time.Now())
	}()
	select {
	case err = <-done:
	case <-ctx.Done():
		err = ctx.Err()
	}
	if err != nil {
		logger.Error("recording failed", "provider", provider, "error", err.Error())
	}
}

func record(home, provider, event string, stdin io.Reader, environ []string, now time.Time) error {
	const limit = 4 << 20
	data, err := io.ReadAll(io.LimitReader(stdin, limit+1))
	if err != nil {
		return fmt.Errorf("read stdin: %w", err)
	}
	r := recording{ReceivedAt: now.UTC().Format(time.RFC3339Nano), Provider: provider, Event: event, Env: []string{}}
	if len(data) > limit {
		data, r.Truncated = data[:limit], true
	}
	if redacted, n := privacy.RedactJSON(data); redacted != nil && !r.Truncated && json.Valid(data) {
		r.Payload, r.Redacted = redacted, n
	} else {
		text, n := privacy.Redact(string(data))
		r.Payload, r.Redacted = text, n
	}
	for _, kv := range environ {
		name, value, _ := strings.Cut(kv, "=")
		if !agentEnv.MatchString(name) {
			continue
		}
		if strings.HasSuffix(name, "_HOOK_EVENT") && safeName.MatchString(value) {
			name += "=" + value
		}
		r.Env = append(r.Env, name)
	}
	slices.Sort(r.Env)

	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(r); err != nil {
		return fmt.Errorf("encode: %w", err)
	}
	return writeNew(filepath.Join(home, "raw", provider, eventName(event, data)), now.UnixMilli(), out.Bytes())
}

// eventName is the directory for a payload.
func eventName(flag string, data []byte) string {
	var p struct {
		Snake string `json:"hook_event_name"`
		Camel string `json:"hookEventName"`
	}
	_ = json.Unmarshal(data, &p) // a payload of another shape has no name
	for _, name := range []string{flag, p.Snake, p.Camel} {
		if safeName.MatchString(name) {
			return name
		}
	}
	return "unknown"
}

// writeNew atomically writes <dir>/<ms>.json, adding a -N suffix rather than
// overwriting.
func writeNew(dir string, ms int64, data []byte) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create directory: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*") // mode 0600
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	defer os.Remove(tmp.Name())
	_, werr := tmp.Write(data)
	if err := errors.Join(werr, tmp.Close()); err != nil {
		return fmt.Errorf("write: %w", err)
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
		return fmt.Errorf("save: %w", err)
	}
	return nil
}
