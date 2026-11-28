CREATE TABLE projects (
  id TEXT PRIMARY KEY, root_path TEXT NOT NULL UNIQUE, name TEXT,
  first_seen INTEGER NOT NULL, last_seen INTEGER NOT NULL
);
CREATE TABLE sessions (
  id TEXT PRIMARY KEY, provider TEXT NOT NULL, project_id TEXT REFERENCES projects(id),
  started_at INTEGER, ended_at INTEGER, last_event_at INTEGER NOT NULL,
  end_reason TEXT, status TEXT NOT NULL DEFAULT 'active',  -- active | ended | abandoned
  model TEXT, cwd TEXT, transcript_path TEXT, git_head_start TEXT, git_head_end TEXT,
  prompt_count INTEGER NOT NULL DEFAULT 0, tool_count INTEGER NOT NULL DEFAULT 0,
  error_count INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX sessions_project_time ON sessions(project_id, last_event_at);
CREATE INDEX sessions_time ON sessions(last_event_at);
CREATE TABLE events (
  id TEXT PRIMARY KEY, session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
  ts INTEGER NOT NULL, kind TEXT NOT NULL,
  tool_name TEXT, tool_category TEXT, tool_use_id TEXT, prompt_id TEXT, agent_id TEXT,
  target TEXT, status TEXT, duration_ms INTEGER,
  body TEXT NOT NULL,            -- full redacted envelope JSON
  ingested_at INTEGER NOT NULL
);
CREATE INDEX events_session_ts ON events(session_id, ts);
CREATE INDEX events_ts ON events(ts);
CREATE INDEX events_kind_ts ON events(kind, ts);
CREATE INDEX events_tool_use ON events(tool_use_id) WHERE tool_use_id IS NOT NULL;
