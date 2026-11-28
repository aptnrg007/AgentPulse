-- Substring search over what tools acted on and over finding evidence, both
-- already redacted.
CREATE VIRTUAL TABLE search_index USING fts5(
  text, event_id UNINDEXED, finding_id UNINDEXED, tokenize = 'trigram'
);
CREATE TRIGGER search_event_added AFTER INSERT ON events WHEN new.target IS NOT NULL BEGIN
  INSERT INTO search_index (text, event_id) VALUES (new.target, new.id);
END;
CREATE TRIGGER search_finding_added AFTER INSERT ON findings BEGIN
  INSERT INTO search_index (text, event_id, finding_id) VALUES (new.evidence, new.event_id, new.id);
END;
CREATE TRIGGER search_event_removed AFTER DELETE ON events WHEN old.target IS NOT NULL BEGIN
  DELETE FROM search_index WHERE event_id = old.id AND finding_id IS NULL;
END;
CREATE TRIGGER search_finding_removed AFTER DELETE ON findings BEGIN
  DELETE FROM search_index WHERE finding_id = old.id;
END;
INSERT INTO search_index (text, event_id) SELECT target, id FROM events WHERE target IS NOT NULL;
INSERT INTO search_index (text, event_id, finding_id) SELECT evidence, event_id, id FROM findings;
