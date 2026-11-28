-- Events get a number of their own. The implicit rowid could be renumbered by
-- VACUUM and reused after a delete, and the event stream relies on it.
-- AUTOINCREMENT never reuses one.
CREATE TABLE events_new (
  seq INTEGER PRIMARY KEY AUTOINCREMENT,
  id TEXT NOT NULL UNIQUE, session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
  ts INTEGER NOT NULL, kind TEXT NOT NULL,
  tool_name TEXT, tool_category TEXT, tool_use_id TEXT, prompt_id TEXT, agent_id TEXT,
  target TEXT, status TEXT, duration_ms INTEGER,
  body TEXT NOT NULL,            -- full redacted envelope JSON
  ingested_at INTEGER NOT NULL
);
INSERT INTO events_new (id, session_id, ts, kind, tool_name, tool_category, tool_use_id, prompt_id, agent_id,
    target, status, duration_ms, body, ingested_at)
  SELECT id, session_id, ts, kind, tool_name, tool_category, tool_use_id, prompt_id, agent_id,
    target, status, duration_ms, body, ingested_at FROM events ORDER BY rowid;
DROP TRIGGER search_event_added;
DROP TRIGGER search_finding_added;
DROP TRIGGER search_event_removed;
DROP TRIGGER search_finding_removed;
DROP TABLE events;
ALTER TABLE events_new RENAME TO events;
CREATE INDEX events_session_ts ON events(session_id, ts);
CREATE INDEX events_ts ON events(ts);
CREATE INDEX events_kind_ts ON events(kind, ts);
CREATE INDEX events_tool_use ON events(tool_use_id) WHERE tool_use_id IS NOT NULL;

-- The search index is found by its own rowid: deleting by one of its columns
-- would scan all of it each time.
DROP TABLE search_index;
CREATE VIRTUAL TABLE search_index USING fts5(text, tokenize = 'trigram');
CREATE TABLE search_map (
  id INTEGER PRIMARY KEY, event_id TEXT NOT NULL, finding_id TEXT
);
CREATE INDEX search_map_event ON search_map(event_id);
CREATE INDEX search_map_finding ON search_map(finding_id) WHERE finding_id IS NOT NULL;

CREATE TRIGGER search_event_added AFTER INSERT ON events WHEN new.target IS NOT NULL BEGIN
  INSERT INTO search_map (event_id) VALUES (new.id);
  INSERT INTO search_index (rowid, text) VALUES (last_insert_rowid(), new.target);
END;
CREATE TRIGGER search_finding_added AFTER INSERT ON findings BEGIN
  INSERT INTO search_map (event_id, finding_id) VALUES (new.event_id, new.id);
  INSERT INTO search_index (rowid, text) VALUES (last_insert_rowid(), new.evidence);
END;
CREATE TRIGGER search_event_removed AFTER DELETE ON events WHEN old.target IS NOT NULL BEGIN
  DELETE FROM search_index WHERE rowid IN (SELECT id FROM search_map WHERE event_id = old.id AND finding_id IS NULL);
  DELETE FROM search_map WHERE event_id = old.id AND finding_id IS NULL;
END;
CREATE TRIGGER search_finding_removed AFTER DELETE ON findings BEGIN
  DELETE FROM search_index WHERE rowid IN (SELECT id FROM search_map WHERE finding_id = old.id);
  DELETE FROM search_map WHERE finding_id = old.id;
END;

INSERT INTO search_map (event_id) SELECT id FROM events WHERE target IS NOT NULL ORDER BY seq;
INSERT INTO search_map (event_id, finding_id) SELECT event_id, id FROM findings;
INSERT INTO search_index (rowid, text)
  SELECT m.id, e.target FROM search_map m JOIN events e ON e.id = m.event_id WHERE m.finding_id IS NULL;
INSERT INTO search_index (rowid, text)
  SELECT m.id, f.evidence FROM search_map m JOIN findings f ON f.id = m.finding_id;

-- Small facts about the database, such as when it was last pruned.
CREATE TABLE meta (key TEXT PRIMARY KEY, value INTEGER NOT NULL);
