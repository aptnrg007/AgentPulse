-- Security findings. The ID is the fingerprint, so that finding the same thing
-- again, live or by a rescan, changes nothing and keeps its status.
CREATE TABLE findings (
  id TEXT PRIMARY KEY,
  session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
  event_id TEXT NOT NULL,
  ts INTEGER NOT NULL,
  rule_id TEXT NOT NULL, category TEXT NOT NULL, severity TEXT NOT NULL, source TEXT NOT NULL,
  tool_name TEXT, evidence TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'open',  -- open | acknowledged | dismissed
  status_changed_at INTEGER,
  created_at INTEGER NOT NULL
);
CREATE INDEX findings_session ON findings(session_id, ts);
CREATE INDEX findings_status_time ON findings(status, ts);
