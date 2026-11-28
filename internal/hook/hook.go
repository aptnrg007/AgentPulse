// Package hook implements `agentpulse hook`, which Claude Code runs for every
// event. Nothing here may fail loudly: no stdout, no non-zero exit, no panic,
// and no waiting past the deadline.
package hook

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sync/atomic"
	"time"

	"github.com/aptnrg007/AgentPulse/internal/config"
	"github.com/aptnrg007/AgentPulse/internal/event"
	"github.com/aptnrg007/AgentPulse/internal/gitrepo"
	"github.com/aptnrg007/AgentPulse/internal/privacy"
	"github.com/aptnrg007/AgentPulse/internal/provider/claude"
	"github.com/aptnrg007/AgentPulse/internal/security"
	"github.com/aptnrg007/AgentPulse/internal/store"
)

const (
	// spoolReserve is the part of the deadline kept back for writing the spool.
	spoolReserve = 40 * time.Millisecond
	// replayMinimum is how much time must remain to start a replay.
	replayMinimum = 100 * time.Millisecond
	// tailBytes is how much of the end of an oversized payload is kept.
	tailBytes = 4 << 10
	// gitTimeout bounds asking git for the current commit.
	gitTimeout = 60 * time.Millisecond
)

// normalize is replaced in tests.
var normalize = claude.Normalize

// Run handles one hook invocation. Failures are logged, never returned.
func Run(ctx context.Context, stdin io.Reader) {
	start := time.Now()
	logger := slog.New(slog.DiscardHandler)
	defer func() {
		// Only the type of a panic value: the value can quote the payload.
		if r := recover(); r != nil {
			logger.Error("hook panicked", "type", fmt.Sprintf("%T", r))
		}
	}()

	home, err := config.Home()
	if err != nil {
		return // nowhere to write or log
	}
	// A broken config.toml gives the defaults, which capture nothing.
	cfg, cfgErr := config.Load(home)
	fileLogger, closeLog := newLogger(home, cfg.Log.Level)
	logger = fileLogger
	defer closeLog()
	if cfgErr != nil {
		logger.Warn("using default config", "error", cfgErr.Error())
	}

	deadline := start.Add(time.Duration(cfg.Hook.DeadlineMS) * time.Millisecond)
	reserve := min(spoolReserve, deadline.Sub(start)/4)
	work, cancel := context.WithDeadline(ctx, deadline.Add(-reserve))
	defer cancel()

	h := &handler{home: home, cfg: cfg, log: logger, deadline: deadline, normalize: normalize}
	ready := make(chan event.Envelope, 1) // the event, once safe to write
	done := make(chan error, 1)
	go func() {
		var err error
		defer func() {
			if r := recover(); r != nil {
				err = fmt.Errorf("panic: %T", r)
			}
			done <- err
		}()
		err = h.process(work, stdin, ready)
	}()

	select {
	case err = <-done:
	case <-work.Done():
		select {
		case err = <-done:
		default:
			err = work.Err()
		}
	}
	if err == nil {
		return
	}
	if h.stored.Load() {
		// The deadline or a failure hit the upkeep, which will run again.
		logger.Warn("event stored; upkeep did not finish", "error", err.Error())
		return
	}
	select {
	case e := <-ready:
		if spoolErr := store.AppendSpool(home, e); spoolErr != nil {
			logger.Error("event lost", "kind", e.Kind, "error", err.Error(), "spool_error", spoolErr.Error())
			return
		}
		logger.Warn("event spooled", "kind", e.Kind, "error", err.Error())
	default:
		logger.Error("event lost before it was ready", "error", err.Error())
	}
}

type handler struct {
	home     string
	cfg      config.Config
	log      *slog.Logger
	deadline time.Time
	stored   atomic.Bool // the current event is in the database
	// normalize is copied so that a goroutine left behind by the deadline
	// never reads the package variable.
	normalize func([]byte, time.Time) (event.Envelope, error)
}

func (h *handler) process(ctx context.Context, stdin io.Reader, ready chan<- event.Envelope) error {
	e, err := h.read(stdin)
	if err != nil {
		return err
	}
	h.gitHead(ctx, &e)
	ready <- e

	db, err := store.Open(ctx, filepath.Join(h.home, store.DBFile))
	if err != nil {
		return err
	}
	defer func() {
		if err := db.Close(); err != nil {
			h.log.Warn("close database", "error", err.Error())
		}
	}()
	if err := db.Ingest(ctx, e); err != nil {
		return err
	}
	h.stored.Store(true)

	if time.Until(h.deadline) < replayMinimum {
		return nil
	}
	result, err := db.ReplaySpool(ctx, h.home, 1)
	if result.Rejected > 0 {
		h.log.Error("spool lines could not be stored", "count", result.Rejected)
	}
	if err != nil {
		return err
	}
	return h.prune(ctx, db)
}

// prune applies the retention setting, at most once a day, if time remains.
func (h *handler) prune(ctx context.Context, db *store.Store) error {
	days := h.cfg.Retention.Days
	if days == 0 || time.Until(h.deadline) < replayMinimum {
		return nil
	}
	now := time.Now()
	deleted, err := db.PruneIfDue(ctx, now, now.AddDate(0, 0, -days))
	if deleted.Sessions > 0 {
		h.log.Info("pruned old sessions", "sessions", deleted.Sessions, "events", deleted.Events)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return nil // the next hook carries on
	}
	return err
}

// gitHead records where the repository is when a session starts and after each
// turn. Never in tool hooks, which are frequent, nor at session end, which has
// little time.
func (h *handler) gitHead(ctx context.Context, e *event.Envelope) {
	if e.Kind != event.SessionStarted && e.Kind != event.TurnCompleted {
		return
	}
	cwd, _ := e.ProviderData["cwd"].(string)
	// A slow repository must not cost the event.
	ctx, cancel := context.WithTimeout(ctx, min(gitTimeout, time.Until(h.deadline)/3))
	defer cancel()
	if root, commit, ok := gitrepo.Head(ctx, cwd); ok {
		e.ProviderData["git_root"], e.ProviderData["git_head"] = root, commit
	}
}

// read turns stdin into an envelope that is safe to write.
func (h *handler) read(stdin io.Reader) (event.Envelope, error) {
	limit := h.cfg.Hook.MaxStdinBytes
	payload, err := io.ReadAll(io.LimitReader(stdin, int64(limit)+1))
	if err != nil {
		return event.Envelope{}, fmt.Errorf("read stdin: %w", err)
	}
	receivedAt := time.Now()

	var head []byte // set if the payload was too large
	if len(payload) > limit {
		tail := &tailWriter{buf: append([]byte(nil), payload[max(0, len(payload)-tailBytes):]...)}
		if _, err := io.Copy(tail, stdin); err != nil {
			return event.Envelope{}, fmt.Errorf("read stdin: %w", err)
		}
		head = payload[:limit]
		if payload, err = claude.Salvage(head, tail.buf); err != nil {
			return event.Envelope{}, fmt.Errorf("payload over %d bytes: %w", limit, err)
		}
	}

	e, err := h.normalize(payload, receivedAt)
	if err != nil {
		return event.Envelope{}, err
	}
	e.Provider.Version = event.NullString(claudeVersion(os.Getenv))
	if head != nil {
		e.ProviderData["truncated"] = true
		e.Output = head // scanned for secrets, then discarded
	}
	// The rules look at the input as it was; what they keep is redacted.
	input := security.Capture(e)
	privacy.Apply(&e, privacy.Policy{
		Prompts:    h.cfg.Capture.Prompts,
		ToolInputs: h.cfg.Capture.ToolInputs,
		ScanBytes:  h.cfg.Hook.ScanResponseBytes,
	})
	h.findings(&e, input)
	return e, nil
}

// findings adds what the security rules find. Whatever goes wrong here, the
// event is still recorded.
func (h *handler) findings(e *event.Envelope, input security.Input) {
	defer func() {
		if r := recover(); r != nil {
			h.log.Error("security rules panicked", "type", fmt.Sprintf("%T", r))
		}
	}()
	engine, err := security.Load(h.home)
	if err != nil {
		h.log.Warn("security rules", "error", err.Error())
	}
	if engine == nil {
		return
	}
	key, err := security.Key(h.home)
	if err != nil {
		h.log.Error("security findings skipped", "error", err.Error())
		return
	}
	userDir, _ := os.UserHomeDir() // without it, ~/ patterns stay unexpanded
	e.Findings = engine.Findings(*e, input, security.Context{Key: key, UserDir: userDir})
}

// tailWriter keeps the last tailBytes written to it.
type tailWriter struct{ buf []byte }

func (w *tailWriter) Write(p []byte) (int, error) {
	if len(p) >= tailBytes {
		w.buf = append(w.buf[:0], p[len(p)-tailBytes:]...)
		return len(p), nil
	}
	w.buf = append(w.buf, p...)
	if over := len(w.buf) - tailBytes; over > 0 {
		w.buf = w.buf[:copy(w.buf, w.buf[over:])]
	}
	return len(p), nil
}

var (
	versionName = regexp.MustCompile(`^\d+\.\d+\.\d+$`)
	aiAgent     = regexp.MustCompile(`^claude-code_(\d+)-(\d+)-(\d+)_`)
)

// claudeVersion reads the Claude Code version from the environment, if it is
// there. Neither variable is documented for hooks.
func claudeVersion(getenv func(string) string) string {
	if v := filepath.Base(getenv("CLAUDE_CODE_EXECPATH")); versionName.MatchString(v) {
		return v
	}
	if m := aiAgent.FindStringSubmatch(getenv("AI_AGENT")); m != nil {
		return m[1] + "." + m[2] + "." + m[3]
	}
	return ""
}

// newLogger logs JSON to <home>/logs/hook.log, or nowhere. Messages must never
// carry payload content.
func newLogger(home, level string) (*slog.Logger, func()) {
	var lvl slog.Level
	_ = lvl.UnmarshalText([]byte(level)) // validated by config; zero is info
	var out io.Writer = io.Discard
	closeLog := func() {}
	dir := filepath.Join(home, "logs")
	if err := os.MkdirAll(dir, 0o700); err == nil || errors.Is(err, fs.ErrExist) {
		if f, err := os.OpenFile(filepath.Join(dir, "hook.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
			out = f
			closeLog = func() { _ = f.Close() }
		}
	}
	return slog.New(slog.NewJSONHandler(out, &slog.HandlerOptions{Level: lvl})), closeLog
}
