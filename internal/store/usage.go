package store

import (
	"context"
	"fmt"
	"time"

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
			var cost any
			if r.ReportedCostUSD != nil {
				cost = *r.ReportedCostUSD
			}
			if _, err := tx.ExecContext(ctx, `
				INSERT OR IGNORE INTO api_requests (request_id, session_id, ts, prompt_id, agent_id, model,
					query_source, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens,
					cache_write_5m_tokens, cache_write_1h_tokens, reported_cost_usd, duration_ms, ingested_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				r.RequestID, r.SessionID, r.Time.UnixMilli(), null(r.PromptID), null(r.AgentID), r.Model,
				null(r.QuerySource), r.InputTokens, r.OutputTokens, r.CacheReadTokens, r.CacheWriteTokens,
				r.CacheWrite5mTokens, r.CacheWrite1hTokens, cost, r.DurationMS, time.Now().UnixMilli()); err != nil {
				return fmt.Errorf("insert api request: %w", err)
			}
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit: %w", err)
		}
		return nil
	})
}
