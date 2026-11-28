-- Model requests reported by telemetry. There is no foreign key to sessions:
-- telemetry can arrive for a session that has no hook events.
CREATE TABLE api_requests (
  request_id TEXT PRIMARY KEY,
  session_id TEXT NOT NULL,
  ts INTEGER NOT NULL,
  prompt_id TEXT, agent_id TEXT, model TEXT NOT NULL, query_source TEXT, speed TEXT,
  input_tokens INTEGER NOT NULL, output_tokens INTEGER NOT NULL, cache_read_tokens INTEGER NOT NULL,
  cache_write_tokens INTEGER NOT NULL, cache_write_5m_tokens INTEGER NOT NULL, cache_write_1h_tokens INTEGER NOT NULL,
  reported_cost_usd REAL, duration_ms INTEGER,
  source TEXT NOT NULL DEFAULT 'otel',
  ingested_at INTEGER NOT NULL
);
CREATE INDEX api_requests_session ON api_requests(session_id, ts);
CREATE INDEX api_requests_ts ON api_requests(ts);
