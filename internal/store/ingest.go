package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/aptnrg007/AgentPulse/internal/event"
)

// ErrInvalid marks an envelope that can never be stored.
var ErrInvalid = errors.New("invalid envelope")

// writable rejects envelopes that are malformed or skipped the privacy policy.
func writable(e event.Envelope) error {
	if err := e.Validate(); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	if e.Output != nil {
		return fmt.Errorf("%w: privacy policy was not applied", ErrInvalid)
	}
	return nil
}

// Ingest stores one event and updates its session, in one transaction.
// Ingesting an event again changes nothing. The envelope must have been through
// the privacy policy.
func (s *Store) Ingest(ctx context.Context, e event.Envelope) error {
	if err := writable(e); err != nil {
		return err
	}
	// Each attempt gets its own copy of e, which ingest fills in.
	return retryBusy(ctx, func() error { return s.ingest(ctx, e) })
}

func (s *Store) ingest(ctx context.Context, e event.Envelope) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit

	if err := resolveProject(ctx, tx, &e); err != nil {
		return err
	}
	ts := e.Time.UnixMilli()
	var projectID any
	if p := e.Project; p != nil {
		projectID = p.ID
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO projects (id, root_path, name, first_seen, last_seen) VALUES (?1, ?2, ?3, ?4, ?4)
			ON CONFLICT (id) DO UPDATE SET
				first_seen = min(first_seen, excluded.first_seen),
				last_seen = max(last_seen, excluded.last_seen)`,
			p.ID, p.Root, filepath.Base(p.Root), ts); err != nil {
			return fmt.Errorf("upsert project: %w", err)
		}
	}

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO sessions (id, provider, last_event_at) VALUES (?, ?, ?) ON CONFLICT (id) DO NOTHING`,
		e.SessionID, e.Provider.Name, ts); err != nil {
		return fmt.Errorf("insert session: %w", err)
	}

	inserted, err := insertEvent(ctx, tx, e)
	if err != nil {
		return err
	}
	if err := updateSession(ctx, tx, e, projectID, inserted); err != nil {
		return err
	}
	if err := updateGit(ctx, tx, e); err != nil {
		return err
	}
	if _, err := insertFindings(ctx, tx, e, e.Findings); err != nil {
		return err
	}
	if r, ok := usageFromEvent(e); ok {
		if err := insertAPIRequest(ctx, tx, r); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

// resolveProject fills e.Project from the session row, or from the working
// directory when the session starts or has no project yet.
func resolveProject(ctx context.Context, tx *sql.Tx, e *event.Envelope) error {
	if e.Kind != event.SessionStarted {
		var p event.Project
		err := tx.QueryRowContext(ctx,
			`SELECT p.id, p.root_path FROM sessions s JOIN projects p ON p.id = s.project_id WHERE s.id = ?`,
			e.SessionID).Scan(&p.ID, &p.Root)
		if err == nil {
			e.Project = &p
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("read session project: %w", err)
		}
	}
	if cwd := dataString(*e, "cwd"); e.Project == nil && filepath.IsAbs(cwd) {
		root := projectRoot(cwd)
		e.Project = &event.Project{ID: event.ProjectID(root), Root: root}
	}
	return nil
}

// projectRoot is the nearest directory at or above cwd that contains .git, or
// cwd itself.
func projectRoot(cwd string) string {
	cwd = filepath.Clean(cwd)
	for dir := cwd; ; {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return cwd
		}
		dir = parent
	}
}

func dataString(e event.Envelope, key string) string {
	v, _ := e.ProviderData[key].(string)
	return v
}

// null stores an empty string as NULL.
func null[T ~string](s T) any {
	if s == "" {
		return nil
	}
	return string(s)
}

func insertEvent(ctx context.Context, tx *sql.Tx, e event.Envelope) (bool, error) {
	body, err := json.Marshal(e)
	if err != nil {
		return false, fmt.Errorf("encode event: %w", err)
	}
	var toolName, category, target, status, duration any
	if t := e.Tool; t != nil {
		toolName, category, target = null(t.Name), null(t.Category), null(t.Target)
	}
	if o := e.Outcome; o != nil {
		status = null(o.Status)
		if o.DurationMS != nil {
			duration = *o.DurationMS
		}
	}
	c := e.Correlation
	res, err := tx.ExecContext(ctx, `
		INSERT OR IGNORE INTO events (id, session_id, ts, kind, tool_name, tool_category,
			tool_use_id, prompt_id, agent_id, target, status, duration_ms, body, ingested_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		e.ID, e.SessionID, e.Time.UnixMilli(), string(e.Kind), toolName, category,
		null(c.ToolUseID), null(c.PromptID), null(c.AgentID), target, status, duration,
		string(body), time.Now().UnixMilli())
	if err != nil {
		return false, fmt.Errorf("insert event: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("insert event: %w", err)
	}
	return n == 1, nil
}

// sessionModel is the model an event says the session uses: a subagent's is
// its own.
func sessionModel(e event.Envelope) string {
	if e.Correlation.AgentID != "" {
		return ""
	}
	return e.ModelName()
}

// updateSession folds the event into its session row. Events can arrive out of
// order when a spool is replayed, so every rule compares times.
func updateSession(ctx context.Context, tx *sql.Tx, e event.Envelope, projectID any, inserted bool) error {
	// Counters move only for an event seen for the first time.
	prompts, tools, failures := 0, 0, 0
	if inserted {
		switch e.Kind {
		case event.PromptSubmitted:
			// A blocked prompt never reached the agent.
			if injected, _ := e.ProviderData["injected"].(bool); !injected && dataString(e, "policy_action") != "blocked" {
				prompts = 1
			}
		case event.ToolStarted:
			tools = 1
		case event.ToolFailed, event.TurnFailed:
			failures = 1
		}
	}
	started := e.Kind == event.SessionStarted
	// A column on the right of SET has its value from before the update.
	_, err := tx.ExecContext(ctx, `
		UPDATE sessions SET
			project_id = CASE WHEN :started THEN coalesce(:project, project_id) ELSE coalesce(project_id, :project) END,
			model = CASE WHEN model IS NULL OR :ts >= last_event_at THEN coalesce(:model, model) ELSE model END,
			cwd = CASE WHEN cwd IS NULL OR :ts >= last_event_at THEN coalesce(:cwd, cwd) ELSE cwd END,
			transcript_path = coalesce(:transcript, transcript_path),
			started_at = CASE WHEN :started THEN min(coalesce(started_at, :ts), :ts) ELSE started_at END,
			last_event_at = max(last_event_at, :ts),
			prompt_count = prompt_count + :prompts,
			tool_count = tool_count + :tools,
			error_count = error_count + :failures
		WHERE id = :id`,
		sql.Named("id", e.SessionID), sql.Named("ts", e.Time.UnixMilli()),
		sql.Named("started", started), sql.Named("project", projectID),
		sql.Named("model", null(sessionModel(e))), sql.Named("cwd", null(dataString(e, "cwd"))),
		sql.Named("transcript", null(dataString(e, "transcript_path"))),
		sql.Named("prompts", prompts), sql.Named("tools", tools), sql.Named("failures", failures))
	if err != nil {
		return fmt.Errorf("update session: %w", err)
	}

	// A session is ended if its latest end is not followed by a start: a
	// resumed session is open again.
	if e.Kind != event.SessionStarted && e.Kind != event.SessionEnded {
		return nil
	}
	_, err = tx.ExecContext(ctx, `
		WITH last AS (
			SELECT ts, json_extract(body, '$.provider_data.reason') AS reason FROM events
			WHERE session_id = ?1 AND kind = 'session.ended'
				AND ts >= coalesce((SELECT max(ts) FROM events WHERE session_id = ?1 AND kind = 'session.started'), 0)
			ORDER BY ts DESC LIMIT 1)
		UPDATE sessions SET
			ended_at = (SELECT ts FROM last),
			end_reason = (SELECT reason FROM last),
			status = CASE WHEN EXISTS (SELECT 1 FROM last) THEN 'ended' ELSE 'active' END
		WHERE id = ?1`, e.SessionID)
	if err != nil {
		return fmt.Errorf("update session end: %w", err)
	}
	return nil
}

// updateGit keeps the session's commits: the start is that of its first start,
// the end that of its latest turn in the same repository. Both are worked out
// from the events, so that arrival order does not matter.
func updateGit(ctx context.Context, tx *sql.Tx, e event.Envelope) error {
	if dataString(e, "git_head") == "" {
		return nil
	}
	_, err := tx.ExecContext(ctx, `
		WITH first AS (
			SELECT json_extract(body, '$.provider_data.git_root') AS root,
				json_extract(body, '$.provider_data.git_head') AS head
			FROM events WHERE session_id = ?1 AND kind = 'session.started'
				AND json_extract(body, '$.provider_data.git_head') IS NOT NULL
			ORDER BY ts LIMIT 1)
		UPDATE sessions SET
			git_root = (SELECT root FROM first),
			git_head_start = (SELECT head FROM first),
			git_head_end = (SELECT json_extract(body, '$.provider_data.git_head') FROM events
				WHERE session_id = ?1 AND kind = 'turn.completed'
					AND json_extract(body, '$.provider_data.git_root') = (SELECT root FROM first)
				ORDER BY ts DESC LIMIT 1)
		WHERE id = ?1`, e.SessionID)
	if err != nil {
		return fmt.Errorf("update session commits: %w", err)
	}
	return nil
}
