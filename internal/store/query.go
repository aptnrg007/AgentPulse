package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/aptnrg007/AgentPulse/internal/event"
)

// Session statuses. Abandoned is worked out when reading and never written.
const (
	StatusActive    = "active"
	StatusEnded     = "ended"
	StatusAbandoned = "abandoned"
)

// Session is one row of the sessions table with its project. Zero times and
// empty strings mean unknown: a session may lack a start, an end or a model.
type Session struct {
	ID             string
	Provider       string
	ProjectID      string
	ProjectName    string
	ProjectRoot    string
	StartedAt      time.Time
	EndedAt        time.Time
	LastEventAt    time.Time
	EndReason      string
	Status         string
	Model          string
	Cwd            string
	TranscriptPath string
	// The repository the session started in, and its commit then and after the
	// last turn.
	GitRoot, GitHeadStart, GitHeadEnd string
	PromptCount                       int
	ToolCount                         int
	ErrorCount                        int
}

// SessionFilter selects sessions. Zero fields do not filter.
type SessionFilter struct {
	Project string // name, root path or ID
	// Search matches part of the ID, project, model or working directory,
	// ignoring case.
	Search string
	Since  time.Time
	Status string
	Limit  int
	// HideEmpty leaves out sessions in which nothing happened: no events but
	// their start and end, and no usage. Reloading an editor makes such ones.
	HideEmpty bool
	// Provider is an agent's ID.
	Provider string
	// IdleTimeout and Now decide which unfinished sessions are abandoned.
	IdleTimeout time.Duration
	Now         time.Time
}

func (f SessionFilter) cutoff() int64 {
	if f.IdleTimeout <= 0 {
		return 0
	}
	now := f.Now
	if now.IsZero() {
		now = time.Now()
	}
	return now.Add(-f.IdleTimeout).UnixMilli()
}

// sessionQuery takes the abandonment cutoff as its first parameter.
const sessionQuery = `
	SELECT * FROM (
		SELECT s.id, s.provider, p.id AS project_id, p.name AS project_name, p.root_path,
			s.started_at, s.ended_at, s.last_event_at, s.end_reason,
			CASE WHEN s.status = 'active' AND s.last_event_at < ? THEN 'abandoned' ELSE s.status END AS status,
			-- Hooks give no model for resumed and headless sessions, so fall back
			-- to what the main thread last asked for.
			coalesce(s.model, (SELECT a.model FROM api_requests a
				WHERE a.session_id = s.id AND a.query_source IN ('repl_main_thread', 'sdk')
				ORDER BY a.ts DESC LIMIT 1)) AS model,
			s.cwd, s.transcript_path, s.git_root, s.git_head_start, s.git_head_end,
			s.prompt_count, s.tool_count, s.error_count
		FROM sessions s LEFT JOIN projects p ON p.id = s.project_id) AS listed`

// ListSessions returns matching sessions, most recently active first.
func (s *Store) ListSessions(ctx context.Context, f SessionFilter) ([]Session, error) {
	query := sessionQuery + ` WHERE 1`
	args := []any{f.cutoff()}
	if f.Project != "" {
		query += ` AND (project_name = ? OR root_path = ? OR project_id = ?)`
		args = append(args, f.Project, f.Project, f.Project)
	}
	if f.HideEmpty {
		query += ` AND (EXISTS (SELECT 1 FROM events e WHERE e.session_id = listed.id
				AND e.kind NOT IN ('session.started', 'session.ended'))
			OR EXISTS (SELECT 1 FROM api_requests r WHERE r.session_id = listed.id))`
	}
	if f.Provider != "" {
		query += ` AND provider = ?`
		args = append(args, f.Provider)
	}
	if f.Search != "" {
		query += ` AND instr(lower(id || ' ' || coalesce(project_name, '') || ' ' ||
			coalesce(model, '') || ' ' || coalesce(cwd, '')), lower(?)) > 0`
		args = append(args, f.Search)
	}
	if !f.Since.IsZero() {
		query += ` AND last_event_at >= ?`
		args = append(args, f.Since.UnixMilli())
	}
	if f.Status != "" {
		query += ` AND status = ?`
		args = append(args, f.Status)
	}
	query += ` ORDER BY last_event_at DESC, id`
	if f.Limit > 0 {
		query += ` LIMIT ?`
		args = append(args, f.Limit)
	}
	return s.sessions(ctx, query, args...)
}

// Errors from GetSession.
var (
	ErrNotFound  = errors.New("no such session")
	ErrAmbiguous = errors.New("more than one session matches")
)

// GetSession finds a session by its ID or a prefix of it, with or without the
// provider. Only IdleTimeout and Now are read from f.
func (s *Store) GetSession(ctx context.Context, prefix string, f SessionFilter) (Session, error) {
	if prefix == "" {
		return Session{}, ErrNotFound
	}
	found, err := s.sessions(ctx, sessionQuery+`
		WHERE id = ?2 OR instr(id, ?2) = 1 OR instr(substr(id, instr(id, ':') + 1), ?2) = 1
		ORDER BY id = ?2 DESC, last_event_at DESC LIMIT 2`, f.cutoff(), prefix)
	switch {
	case err != nil:
		return Session{}, err
	case len(found) == 0:
		return Session{}, fmt.Errorf("%w: %s", ErrNotFound, prefix)
	case len(found) > 1 && found[0].ID != prefix:
		return Session{}, fmt.Errorf("%w: %s", ErrAmbiguous, prefix)
	}
	return found[0], nil
}

func (s *Store) sessions(ctx context.Context, query string, args ...any) ([]Session, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query sessions: %w", err)
	}
	defer rows.Close()
	var out []Session
	for rows.Next() {
		var v Session
		var projectID, name, root, reason, model, cwd, transcript, gitRoot, gitStart, gitEnd sql.NullString
		var started, ended sql.NullInt64
		var last int64
		if err := rows.Scan(&v.ID, &v.Provider, &projectID, &name, &root, &started, &ended, &last,
			&reason, &v.Status, &model, &cwd, &transcript, &gitRoot, &gitStart, &gitEnd,
			&v.PromptCount, &v.ToolCount, &v.ErrorCount); err != nil {
			return nil, fmt.Errorf("scan session: %w", err)
		}
		v.ProjectID, v.ProjectName, v.ProjectRoot = projectID.String, name.String, root.String
		v.EndReason, v.Model, v.Cwd, v.TranscriptPath = reason.String, model.String, cwd.String, transcript.String
		v.GitRoot, v.GitHeadStart, v.GitHeadEnd = gitRoot.String, gitStart.String, gitEnd.String
		v.StartedAt, v.EndedAt = millis(started), millis(ended)
		v.LastEventAt = time.UnixMilli(last).UTC()
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("query sessions: %w", err)
	}
	return out, nil
}

func millis(v sql.NullInt64) time.Time {
	if !v.Valid {
		return time.Time{}
	}
	return time.UnixMilli(v.Int64).UTC()
}

// EventFilter selects events. Zero fields do not filter.
type EventFilter struct {
	SessionID string
	Kind      event.Kind
	Since     time.Time
	// Limit keeps only the latest events.
	Limit int
}

// ListEvents returns matching events, oldest first.
func (s *Store) ListEvents(ctx context.Context, f EventFilter) ([]event.Envelope, error) {
	where := []string{"1"}
	var args []any
	add := func(condition string, v any) {
		where = append(where, condition)
		args = append(args, v)
	}
	if f.SessionID != "" {
		add("session_id = ?", f.SessionID)
	}
	if f.Kind != "" {
		add("kind = ?", string(f.Kind))
	}
	if !f.Since.IsZero() {
		add("ts >= ?", f.Since.UnixMilli())
	}
	query := `SELECT body FROM events WHERE ` + strings.Join(where, " AND ") + ` ORDER BY ts DESC, rowid DESC`
	if f.Limit > 0 {
		query += ` LIMIT ?`
		args = append(args, f.Limit)
	}
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query events: %w", err)
	}
	defer rows.Close()
	var out []event.Envelope
	for rows.Next() {
		var body []byte
		if err := rows.Scan(&body); err != nil {
			return nil, fmt.Errorf("scan event: %w", err)
		}
		var e event.Envelope
		if err := json.Unmarshal(body, &e); err != nil {
			return nil, fmt.Errorf("decode event: %w", err)
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("query events: %w", err)
	}
	slices.Reverse(out)
	return out, nil
}

// Stats summarizes the database.
type Stats struct {
	Events, Sessions, APIRequests int
	LastEvent                     time.Time // zero if there is none
}

// Stats counts what is stored.
func (s *Store) Stats(ctx context.Context) (Stats, error) {
	var v Stats
	var last sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT
		(SELECT count(*) FROM events), (SELECT count(*) FROM sessions), (SELECT count(*) FROM api_requests),
		(SELECT max(ts) FROM events)`).
		Scan(&v.Events, &v.Sessions, &v.APIRequests, &last)
	if err != nil {
		return v, fmt.Errorf("read stats: %w", err)
	}
	v.LastEvent = millis(last)
	return v, nil
}

// QuickCheck runs SQLite's integrity check.
func (s *Store) QuickCheck(ctx context.Context) error {
	var result string
	if err := s.db.QueryRowContext(ctx, "PRAGMA quick_check(1)").Scan(&result); err != nil {
		return fmt.Errorf("quick_check: %w", err)
	}
	if result != "ok" {
		return fmt.Errorf("quick_check: %s", result)
	}
	return nil
}

// Activity adds up the sessions active since a time.
type Activity struct {
	Sessions int `json:"sessions"`
	Prompts  int `json:"prompts"`
	Tools    int `json:"tools"`
	Errors   int `json:"errors"`
}

// Activity counts what happened in the events since a time.
func (s *Store) Activity(ctx context.Context, since time.Time, provider string) (Activity, error) {
	var from int64
	if !since.IsZero() {
		from = since.UnixMilli()
	}
	var a Activity
	// Events, not session counters: a long session may predate the period.
	err := s.db.QueryRowContext(ctx, `
		SELECT (SELECT count(*) FROM (
				-- Sessions in which something happened: UNION counts each once.
				SELECT session_id FROM events WHERE ts >= ?1 AND kind NOT IN ('session.started', 'session.ended')
					AND (?2 = '' OR instr(session_id, ?2 || ':') = 1)
				UNION
				SELECT session_id FROM api_requests WHERE ts >= ?1 AND (?2 = '' OR provider = ?2)
					AND session_id IN (SELECT id FROM sessions))),
			coalesce(sum(kind = 'prompt.submitted' AND json_extract(body, '$.provider_data.injected') IS NULL), 0),
			coalesce(sum(kind = 'tool.started'), 0),
			coalesce(sum(kind IN ('tool.failed', 'turn.failed')), 0)
		FROM events WHERE ts >= ?1 AND (?2 = '' OR instr(session_id, ?2 || ':') = 1)`, from, provider).Scan(&a.Sessions, &a.Prompts, &a.Tools, &a.Errors)
	if err != nil {
		return a, fmt.Errorf("count activity: %w", err)
	}
	return a, nil
}

// ToolCount is how often a tool was called.
type ToolCount struct {
	Tool  string `json:"tool"`
	Count int    `json:"count"`
}

// TopTools lists the most called tools since a time.
func (s *Store) TopTools(ctx context.Context, since time.Time, limit int, provider string) ([]ToolCount, error) {
	var from int64
	if !since.IsZero() {
		from = since.UnixMilli()
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT tool_name, count(*) AS n FROM events
		WHERE kind = 'tool.started' AND ts >= ?1 AND tool_name IS NOT NULL
			AND (?3 = '' OR instr(session_id, ?3 || ':') = 1)
		GROUP BY tool_name ORDER BY n DESC, tool_name LIMIT ?2`, from, limit, provider)
	if err != nil {
		return nil, fmt.Errorf("count tools: %w", err)
	}
	defer rows.Close()
	out := []ToolCount{}
	for rows.Next() {
		var c ToolCount
		if err := rows.Scan(&c.Tool, &c.Count); err != nil {
			return nil, fmt.Errorf("scan tool count: %w", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// StreamEvent is an event with its position in arrival order.
type StreamEvent struct {
	Seq   int64
	Event []byte // the encoded envelope
}

// LastSeq is the position of the newest event.
func (s *Store) LastSeq(ctx context.Context) (int64, error) {
	var seq int64
	if err := s.db.QueryRowContext(ctx, "SELECT coalesce(max(rowid), 0) FROM events").Scan(&seq); err != nil {
		return 0, fmt.Errorf("read last position: %w", err)
	}
	return seq, nil
}

// EventsAfter returns events that arrived after a position, in arrival order.
func (s *Store) EventsAfter(ctx context.Context, seq int64, limit int) ([]StreamEvent, error) {
	rows, err := s.db.QueryContext(ctx,
		"SELECT rowid, body FROM events WHERE rowid > ? ORDER BY rowid LIMIT ?", seq, limit)
	if err != nil {
		return nil, fmt.Errorf("query new events: %w", err)
	}
	defer rows.Close()
	var out []StreamEvent
	for rows.Next() {
		var e StreamEvent
		if err := rows.Scan(&e.Seq, &e.Event); err != nil {
			return nil, fmt.Errorf("scan new event: %w", err)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// FindingCounts is how many findings each agent has had since a time.
func (s *Store) FindingCounts(ctx context.Context, since time.Time) (map[string]int, error) {
	var from int64
	if !since.IsZero() {
		from = since.UnixMilli()
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT substr(session_id, 1, instr(session_id, ':') - 1), count(*) FROM findings
		WHERE ts >= ? GROUP BY 1`, from)
	if err != nil {
		return nil, fmt.Errorf("count findings: %w", err)
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var provider string
		var n int
		if err := rows.Scan(&provider, &n); err != nil {
			return nil, fmt.Errorf("scan finding count: %w", err)
		}
		out[provider] = n
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("count findings: %w", err)
	}
	return out, nil
}
