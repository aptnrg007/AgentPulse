-- Usage from several agents. Request IDs are unique only per agent, and a count
-- an agent does not report is NULL rather than zero. Everything stored so far
-- came from Claude Code's telemetry.
CREATE TABLE api_requests_new (
  provider TEXT NOT NULL,
  request_id TEXT NOT NULL,
  session_id TEXT NOT NULL,
  ts INTEGER NOT NULL,
  prompt_id TEXT, agent_id TEXT, model TEXT NOT NULL, query_source TEXT, speed TEXT,
  input_tokens INTEGER, output_tokens INTEGER, cache_read_tokens INTEGER,
  cache_write_tokens INTEGER, cache_write_5m_tokens INTEGER, cache_write_1h_tokens INTEGER,
  reasoning_tokens INTEGER,
  reported_cost_usd REAL, duration_ms INTEGER,
  source TEXT NOT NULL DEFAULT 'otel',
  ingested_at INTEGER NOT NULL,
  PRIMARY KEY (provider, request_id)
);
INSERT INTO api_requests_new (provider, request_id, session_id, ts, prompt_id, agent_id, model, query_source,
    speed, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, cache_write_5m_tokens,
    cache_write_1h_tokens, reported_cost_usd, duration_ms, source, ingested_at)
  SELECT 'claude_code', request_id, session_id, ts, prompt_id, agent_id, model, query_source,
    speed, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, cache_write_5m_tokens,
    cache_write_1h_tokens, reported_cost_usd, duration_ms, source, ingested_at
  FROM api_requests;
DROP TABLE api_requests;
ALTER TABLE api_requests_new RENAME TO api_requests;
CREATE INDEX api_requests_session ON api_requests(session_id, ts);
CREATE INDEX api_requests_ts ON api_requests(ts);

CREATE INDEX sessions_provider ON sessions(provider, last_event_at);
