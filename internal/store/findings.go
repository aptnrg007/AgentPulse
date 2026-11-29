package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/aptnrg007/AgentPulse/internal/event"
)

// Finding statuses.
const (
	FindingOpen         = "open"
	FindingAcknowledged = "acknowledged"
	FindingDismissed    = "dismissed"
)

// Finding is a stored security finding.
type Finding struct {
	ID        string    `json:"id"`
	SessionID string    `json:"session_id"`
	EventID   string    `json:"event_id"`
	Time      time.Time `json:"time"`
	Rule      string    `json:"rule"`
	Category  string    `json:"category"`
	Severity  string    `json:"severity"`
	Source    string    `json:"source"`
	Tool      string    `json:"tool,omitempty"`
	Evidence  string    `json:"evidence"`
	Status    string    `json:"status"`
	// Outcome is what became of the tool call: ran, failed, rejected or "no
	// result". A finding is raised when a call is attempted. For a prompt it is
	// what the policy did: blocked, warned or empty.
	Outcome string `json:"outcome,omitempty"`
}

// insertFindings stores an event's findings that are not already stored, and
// returns how many were new.
func insertFindings(ctx context.Context, tx *sql.Tx, e event.Envelope, findings []event.Finding) (int, error) {
	var tool any
	if e.Tool != nil {
		tool = e.Tool.Name
	}
	added := 0
	for _, f := range findings {
		res, err := tx.ExecContext(ctx, `
			INSERT OR IGNORE INTO findings (id, session_id, event_id, ts, rule_id, category, severity, source,
				tool_name, evidence, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			f.Fingerprint, e.SessionID, e.ID, e.Time.UnixMilli(), f.Rule, f.Category, f.Severity, f.Source,
			tool, f.Evidence, time.Now().UnixMilli())
		if err != nil {
			return 0, fmt.Errorf("insert finding: %w", err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return 0, fmt.Errorf("insert finding: %w", err)
		}
		added += int(n)
	}
	return added, nil
}

// AddFindings stores findings for an event that is already stored, as a rescan
// does, and returns how many were new.
func (s *Store) AddFindings(ctx context.Context, e event.Envelope, findings []event.Finding) (int, error) {
	if len(findings) == 0 {
		return 0, nil
	}
	added := 0
	err := retryBusy(ctx, func() error {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return fmt.Errorf("begin: %w", err)
		}
		defer tx.Rollback() //nolint:errcheck // a no-op after Commit
		if added, err = insertFindings(ctx, tx, e, findings); err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit: %w", err)
		}
		return nil
	})
	return added, err
}

// FindingFilter selects findings. Zero fields do not filter.
type FindingFilter struct {
	Status    string
	Severity  string
	SessionID string
	Since     time.Time
	Limit     int
}

// findingColumns also works out each call's outcome from its other events, so
// that it is current whenever it is read.
const findingColumns = `SELECT id, session_id, event_id, ts, rule_id, category, severity, source,
	tool_name, evidence, status,
	(SELECT CASE
			WHEN e.kind = 'prompt.submitted' THEN json_extract(e.body, '$.provider_data.policy_action')
			WHEN e.tool_use_id IS NULL THEN NULL
			WHEN EXISTS (SELECT 1 FROM events o WHERE o.tool_use_id = e.tool_use_id AND o.session_id = e.session_id
				AND (o.kind = 'permission.denied' OR o.kind = 'permission.decided'
					AND json_extract(o.body, '$.provider_data.decision') = 'reject')) THEN 'rejected'
			WHEN EXISTS (SELECT 1 FROM events o WHERE o.tool_use_id = e.tool_use_id AND o.session_id = e.session_id
				AND o.kind = 'tool.failed') THEN 'failed'
			WHEN EXISTS (SELECT 1 FROM events o WHERE o.tool_use_id = e.tool_use_id AND o.session_id = e.session_id
				AND o.kind = 'tool.completed') THEN 'ran'
			ELSE 'no result'
		END FROM events e WHERE e.id = findings.event_id) AS outcome
	FROM findings`

// ListFindings returns matching findings, most severe first and then newest.
func (s *Store) ListFindings(ctx context.Context, f FindingFilter) ([]Finding, error) {
	where := []string{"1"}
	var args []any
	add := func(condition string, v any) {
		where = append(where, condition)
		args = append(args, v)
	}
	if f.Status != "" {
		add("status = ?", f.Status)
	}
	if f.Severity != "" {
		add("severity = ?", f.Severity)
	}
	if f.SessionID != "" {
		add("session_id = ?", f.SessionID)
	}
	if !f.Since.IsZero() {
		add("ts >= ?", f.Since.UnixMilli())
	}
	query := findingColumns + " WHERE " + strings.Join(where, " AND ") + `
		ORDER BY CASE severity WHEN 'critical' THEN 0 WHEN 'high' THEN 1 WHEN 'medium' THEN 2
			WHEN 'low' THEN 3 ELSE 4 END, ts DESC, id`
	if f.Limit > 0 {
		query += " LIMIT ?"
		args = append(args, f.Limit)
	}
	return s.findings(ctx, query, args...)
}

func (s *Store) findings(ctx context.Context, query string, args ...any) ([]Finding, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query findings: %w", err)
	}
	defer rows.Close()
	out := []Finding{}
	for rows.Next() {
		var f Finding
		var ts int64
		var tool, outcome sql.NullString
		if err := rows.Scan(&f.ID, &f.SessionID, &f.EventID, &ts, &f.Rule, &f.Category, &f.Severity,
			&f.Source, &tool, &f.Evidence, &f.Status, &outcome); err != nil {
			return nil, fmt.Errorf("scan finding: %w", err)
		}
		f.Time, f.Tool, f.Outcome = time.UnixMilli(ts).UTC(), tool.String, outcome.String
		out = append(out, f)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("query findings: %w", err)
	}
	return out, nil
}

// Errors from SetFindingStatus.
var (
	ErrNoFinding        = errors.New("no such finding")
	ErrAmbiguousFinding = errors.New("more than one finding matches")
)

// SetFindingStatus changes the status of the finding whose ID starts with
// prefix, and returns it.
func (s *Store) SetFindingStatus(ctx context.Context, prefix, status string) (Finding, error) {
	if !slices.Contains([]string{FindingOpen, FindingAcknowledged, FindingDismissed}, status) {
		return Finding{}, fmt.Errorf("unknown status %q", status)
	}
	if prefix == "" {
		return Finding{}, ErrNoFinding
	}
	found, err := s.findings(ctx, findingColumns+" WHERE instr(id, ?) = 1 LIMIT 2", prefix)
	switch {
	case err != nil:
		return Finding{}, err
	case len(found) == 0:
		return Finding{}, fmt.Errorf("%w: %s", ErrNoFinding, prefix)
	case len(found) > 1:
		return Finding{}, fmt.Errorf("%w: %s", ErrAmbiguousFinding, prefix)
	}
	if _, err := s.db.ExecContext(ctx, "UPDATE findings SET status = ?, status_changed_at = ? WHERE id = ?",
		status, time.Now().UnixMilli(), found[0].ID); err != nil {
		return Finding{}, fmt.Errorf("update finding: %w", err)
	}
	found[0].Status = status
	return found[0], nil
}
