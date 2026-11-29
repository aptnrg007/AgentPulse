package store

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/aptnrg007/AgentPulse/internal/event"
	"github.com/aptnrg007/AgentPulse/internal/usage"
)

// IngestAPIRequests stores model requests. One already stored is left alone.
func (s *Store) IngestAPIRequests(ctx context.Context, requests []usage.APIRequest) error {
	if len(requests) == 0 {
		return nil
	}
	return retryBusy(ctx, func() error {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return fmt.Errorf("begin: %w", err)
		}
		defer tx.Rollback() //nolint:errcheck // a no-op after Commit
		for _, r := range requests {
			if err := insertAPIRequest(ctx, tx, r); err != nil {
				return err
			}
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit: %w", err)
		}
		return nil
	})
}

// insertAPIRequest stores one request, unless it is already there.
func insertAPIRequest(ctx context.Context, tx *sql.Tx, r usage.APIRequest) error {
	var cost any
	if r.ReportedCostUSD != nil {
		cost = *r.ReportedCostUSD
	}
	_, err := tx.ExecContext(ctx, `
		INSERT OR IGNORE INTO api_requests (provider, request_id, session_id, ts, prompt_id, agent_id, model,
			query_source, speed, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens,
			cache_write_5m_tokens, cache_write_1h_tokens, reported_cost_usd, duration_ms, ingested_at,
			reasoning_tokens, source)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.Provider(), r.RequestID, r.SessionID, r.Time.UnixMilli(), null(r.PromptID), null(r.AgentID), r.Model,
		null(r.QuerySource), null(r.Speed), r.InputTokens, r.OutputTokens, r.CacheReadTokens, r.CacheWriteTokens,
		r.CacheWrite5mTokens, r.CacheWrite1hTokens, cost, r.DurationMS, time.Now().UnixMilli(),
		r.ReasoningTokens, cmp.Or(r.Source, "otel"))
	if err != nil {
		return fmt.Errorf("insert api request: %w", err)
	}
	return nil
}

// usageFromEvent is the request a completed model event reports, for agents
// whose hooks carry token usage.
func usageFromEvent(e event.Envelope) (usage.APIRequest, bool) {
	u, id := e.Usage, string(e.Correlation.RequestID)
	if e.Kind != event.ModelCompleted || u == nil || e.Model == nil || id == "" {
		return usage.APIRequest{}, false
	}
	// A retry is another request.
	if attempt := fmt.Sprint(e.ProviderData["attempt"]); attempt != "1" && attempt != "<nil>" {
		id += "/" + attempt
	}
	count := func(n *int64) int64 {
		if n == nil {
			return 0
		}
		return *n
	}
	return usage.APIRequest{
		RequestID: id, SessionID: e.SessionID, Time: e.Time, Model: e.Model.Name, Source: "hook",
		PromptID: string(e.Correlation.PromptID), AgentID: string(e.Correlation.AgentID),
		QuerySource: dataString(e, "request_kind"), InputTokens: count(u.Input), OutputTokens: count(u.Output),
		CacheReadTokens: count(u.CacheRead), CacheWriteTokens: count(u.CacheWrite), ReasoningTokens: u.Reasoning,
	}, true
}

// ListAPIRequests returns requests since a time, oldest first, with the project
// of their session. A session ID limits them to that session.
func (s *Store) ListAPIRequests(ctx context.Context, since time.Time, sessionID string) ([]usage.Row, error) {
	query := `
		SELECT a.request_id, a.session_id, a.ts, a.prompt_id, a.agent_id, a.model, a.query_source, a.speed,
			-- Sums treat a count that was not reported as nothing.
			coalesce(a.input_tokens, 0), coalesce(a.output_tokens, 0), coalesce(a.cache_read_tokens, 0),
			coalesce(a.cache_write_tokens, 0), coalesce(a.cache_write_5m_tokens, 0),
			coalesce(a.cache_write_1h_tokens, 0), a.reported_cost_usd, a.duration_ms,
			p.id, p.name, a.reasoning_tokens, a.source
		FROM api_requests a
		LEFT JOIN sessions s ON s.id = a.session_id
		LEFT JOIN projects p ON p.id = s.project_id
		WHERE a.ts >= ?`
	var from int64
	if !since.IsZero() {
		from = since.UnixMilli()
	}
	args := []any{from}
	if sessionID != "" {
		query += ` AND a.session_id = ?`
		args = append(args, sessionID)
	}
	rows, err := s.db.QueryContext(ctx, query+` ORDER BY a.ts, a.request_id`, args...)
	if err != nil {
		return nil, fmt.Errorf("query api requests: %w", err)
	}
	defer rows.Close()
	var out []usage.Row
	for rows.Next() {
		var r usage.Row
		var prompt, agent, source, speed, projectID, project sql.NullString
		var cost sql.NullFloat64
		var duration sql.NullInt64
		var ts int64
		if err := rows.Scan(&r.RequestID, &r.SessionID, &ts, &prompt, &agent, &r.Model, &source, &speed,
			&r.InputTokens, &r.OutputTokens, &r.CacheReadTokens, &r.CacheWriteTokens,
			&r.CacheWrite5mTokens, &r.CacheWrite1hTokens, &cost, &duration, &projectID, &project,
			&r.ReasoningTokens, &r.Source); err != nil {
			return nil, fmt.Errorf("scan api request: %w", err)
		}
		r.Time = time.UnixMilli(ts).UTC()
		r.PromptID, r.AgentID, r.QuerySource, r.Speed = prompt.String, agent.String, source.String, speed.String
		r.ProjectID, r.Project = projectID.String, project.String
		r.DurationMS = duration.Int64
		if cost.Valid {
			r.ReportedCostUSD = &cost.Float64
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("query api requests: %w", err)
	}
	return out, nil
}

// Coverage counts the sessions active since a time with and without usage data.
// A session known only from telemetry counts as having it.
func (s *Store) Coverage(ctx context.Context, since time.Time, provider string) (usage.Coverage, error) {
	var from int64
	if !since.IsZero() {
		from = since.UnixMilli()
	}
	var c usage.Coverage
	err := s.db.QueryRowContext(ctx, `
		WITH used AS (SELECT DISTINCT session_id AS id FROM api_requests
			WHERE ts >= ?1 AND (?2 = '' OR provider = ?2)),
		recorded AS (SELECT id FROM sessions WHERE last_event_at >= ?1 AND (?2 = '' OR provider = ?2))
		SELECT (SELECT count(*) FROM used),
			(SELECT count(*) FROM recorded WHERE id NOT IN (SELECT id FROM used))`, from, provider).
		Scan(&c.SessionsWithUsage, &c.SessionsWithoutUsage)
	if err != nil {
		return c, fmt.Errorf("count coverage: %w", err)
	}
	return c, nil
}
