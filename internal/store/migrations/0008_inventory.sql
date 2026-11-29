-- This machine, and where AgentPulse added hooks.
CREATE TABLE workstation (
  id INTEGER PRIMARY KEY CHECK (id = 1),
  hostname TEXT NOT NULL, os TEXT NOT NULL, arch TEXT NOT NULL,
  updated_at INTEGER NOT NULL
);
CREATE TABLE installations (
  provider TEXT NOT NULL,
  settings_file TEXT NOT NULL,
  binary TEXT NOT NULL,
  events TEXT NOT NULL, -- a JSON array of the hook events registered
  agent_version TEXT,
  installed_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  PRIMARY KEY (provider, settings_file)
);
