package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/aptnrg007/AgentPulse/internal/event"
)

// SearchFilter selects events across sessions. Zero fields do not filter.
type SearchFilter struct {
	// Text is found, ignoring case, in a target or a finding's evidence.
	Text      string
	Kind      event.Kind
	Tool      string
	Severity  string // events with a finding of this severity
	Project   string // name, root path or ID
	Provider  string // an agent's ID
	SessionID string
	Since     time.Time
	Limit     int
}

// Match is an event found by a search.
type Match struct {
	Event   event.Envelope `json:"event"`
	Project string         `json:"project,omitempty"`
	// Severities are those of the findings on the event.
	Severities []string `json:"severities"`
}

// trigram is the shortest text the index can find.
const trigram = 3

// Search returns matching events, newest first.
func (s *Store) Search(ctx context.Context, f SearchFilter) ([]Match, error) {
	where := []string{"1"}
	var args []any
	add := func(condition string, values ...any) {
		where = append(where, condition)
		args = append(args, values...)
	}
	switch text := strings.ReplaceAll(f.Text, "\x00", ""); {
	case text == "":
	case utf8.RuneCountInString(text) >= trigram:
		// Quoted, the text is one literal phrase and not a query language.
		add(`e.id IN (SELECT m.event_id FROM search_index i JOIN search_map m ON m.id = i.rowid
			WHERE search_index MATCH ?)`,
			`"`+strings.ReplaceAll(text, `"`, `""`)+`"`)
	default:
		add(`(instr(lower(coalesce(e.target, '')), lower(?)) > 0 OR EXISTS (SELECT 1 FROM findings x
			WHERE x.event_id = e.id AND instr(lower(x.evidence), lower(?)) > 0))`, text, text)
	}
	if f.Kind != "" {
		add("e.kind = ?", string(f.Kind))
	}
	if f.Tool != "" {
		add("e.tool_name = ?", f.Tool)
	}
	if f.Severity != "" {
		add("EXISTS (SELECT 1 FROM findings x WHERE x.event_id = e.id AND x.severity = ?)", f.Severity)
	}
	if f.Project != "" {
		add("(p.name = ? OR p.root_path = ? OR p.id = ?)", f.Project, f.Project, f.Project)
	}
	if f.Provider != "" {
		add("s.provider = ?", f.Provider)
	}
	if f.SessionID != "" {
		add("e.session_id = ?", f.SessionID)
	}
	if !f.Since.IsZero() {
		add("e.ts >= ?", f.Since.UnixMilli())
	}
	query := `
		SELECT e.body, p.name,
			(SELECT group_concat(severity) FROM findings x WHERE x.event_id = e.id)
		FROM events e
		JOIN sessions s ON s.id = e.session_id
		LEFT JOIN projects p ON p.id = s.project_id
		WHERE ` + strings.Join(where, " AND ") + `
		ORDER BY e.ts DESC, e.rowid DESC`
	if f.Limit > 0 {
		query += " LIMIT ?"
		args = append(args, f.Limit)
	}
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("search: %w", err)
	}
	defer rows.Close()
	out := []Match{}
	for rows.Next() {
		var body []byte
		var project, severities sql.NullString
		if err := rows.Scan(&body, &project, &severities); err != nil {
			return nil, fmt.Errorf("scan match: %w", err)
		}
		m := Match{Project: project.String, Severities: []string{}}
		if err := json.Unmarshal(body, &m.Event); err != nil {
			return nil, fmt.Errorf("decode event: %w", err)
		}
		if severities.String != "" {
			m.Severities = strings.Split(severities.String, ",")
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("search: %w", err)
	}
	return out, nil
}

// SearchOptions are the values there are to filter by.
type SearchOptions struct {
	Tools    []string `json:"tools"`
	Projects []string `json:"projects"`
}

// SearchOptions lists the tools and projects that have been recorded.
func (s *Store) SearchOptions(ctx context.Context) (SearchOptions, error) {
	var out SearchOptions
	var err error
	if out.Tools, err = s.column(ctx, "SELECT DISTINCT tool_name FROM events WHERE tool_name IS NOT NULL ORDER BY 1"); err != nil {
		return out, err
	}
	out.Projects, err = s.column(ctx, "SELECT DISTINCT name FROM projects WHERE name IS NOT NULL ORDER BY 1")
	return out, err
}

func (s *Store) column(ctx context.Context, query string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("list values: %w", err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, fmt.Errorf("scan value: %w", err)
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// ExportSession returns a session's stored envelopes, oldest first.
func (s *Store) ExportSession(ctx context.Context, sessionID string) ([][]byte, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT body FROM events WHERE session_id = ? ORDER BY ts, rowid", sessionID)
	if err != nil {
		return nil, fmt.Errorf("export: %w", err)
	}
	defer rows.Close()
	var out [][]byte
	for rows.Next() {
		var body []byte
		if err := rows.Scan(&body); err != nil {
			return nil, fmt.Errorf("export: %w", err)
		}
		out = append(out, body)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("export: %w", err)
	}
	return out, nil
}
