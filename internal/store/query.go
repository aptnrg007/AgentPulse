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
	PromptCount    int
	ToolCount      int
	ErrorCount     int
}

// SessionFilter selects sessions. Zero fields do not filter.
type SessionFilter struct {
	Project string // name, root path or ID
	Since   time.Time
	Status  string
	Limit   int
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
			s.model, s.cwd, s.transcript_path, s.prompt_count, s.tool_count, s.error_count
		FROM sessions s LEFT JOIN projects p ON p.id = s.project_id)`

// ListSessions returns matching sessions, most recently active first.
func (s *Store) ListSessions(ctx context.Context, f SessionFilter) ([]Session, error) {
	query := sessionQuery + ` WHERE 1`
	args := []any{f.cutoff()}
	if f.Project != "" {
		query += ` AND (project_name = ? OR root_path = ? OR project_id = ?)`
		args = append(args, f.Project, f.Project, f.Project)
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
		var projectID, name, root, reason, model, cwd, transcript sql.NullString
		var started, ended sql.NullInt64
		var last int64
		if err := rows.Scan(&v.ID, &v.Provider, &projectID, &name, &root, &started, &ended, &last,
			&reason, &v.Status, &model, &cwd, &transcript,
			&v.PromptCount, &v.ToolCount, &v.ErrorCount); err != nil {
			return nil, fmt.Errorf("scan session: %w", err)
		}
		v.ProjectID, v.ProjectName, v.ProjectRoot = projectID.String, name.String, root.String
		v.EndReason, v.Model, v.Cwd, v.TranscriptPath = reason.String, model.String, cwd.String, transcript.String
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
