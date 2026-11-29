package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Workstation is the machine AgentPulse runs on.
type Workstation struct {
	Hostname  string    `json:"hostname"`
	OS        string    `json:"os"`
	Arch      string    `json:"arch"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Installation is the hooks AgentPulse added to one settings file. It records
// what install did: the file may have been edited since.
type Installation struct {
	Provider     string    `json:"provider"`
	SettingsFile string    `json:"settings_file"`
	Binary       string    `json:"binary"`
	Events       []string  `json:"events"`
	AgentVersion string    `json:"agent_version,omitempty"`
	InstalledAt  time.Time `json:"installed_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// SaveWorkstation replaces the record of this machine.
func (s *Store) SaveWorkstation(ctx context.Context, w Workstation) error {
	return retryBusy(ctx, func() error {
		_, err := s.db.ExecContext(ctx, `
			INSERT INTO workstation (id, hostname, os, arch, updated_at) VALUES (1, ?, ?, ?, ?)
			ON CONFLICT (id) DO UPDATE SET hostname = excluded.hostname, os = excluded.os,
				arch = excluded.arch, updated_at = excluded.updated_at`,
			w.Hostname, w.OS, w.Arch, w.UpdatedAt.UnixMilli())
		if err != nil {
			return fmt.Errorf("save workstation: %w", err)
		}
		return nil
	})
}

// Workstation returns the record of this machine, or nil if there is none.
func (s *Store) Workstation(ctx context.Context) (*Workstation, error) {
	var w Workstation
	var updated int64
	err := s.db.QueryRowContext(ctx, "SELECT hostname, os, arch, updated_at FROM workstation").
		Scan(&w.Hostname, &w.OS, &w.Arch, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read workstation: %w", err)
	}
	w.UpdatedAt = time.UnixMilli(updated).UTC()
	return &w, nil
}

// SaveInstallation records the hooks in a settings file, as of i.UpdatedAt. The
// time they were first installed is kept.
func (s *Store) SaveInstallation(ctx context.Context, i Installation) error {
	events, err := json.Marshal(i.Events)
	if err != nil {
		return fmt.Errorf("encode events: %w", err)
	}
	return retryBusy(ctx, func() error {
		_, err := s.db.ExecContext(ctx, `
			INSERT INTO installations (provider, settings_file, binary, events, agent_version, installed_at, updated_at)
			VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?6)
			ON CONFLICT (provider, settings_file) DO UPDATE SET binary = excluded.binary, events = excluded.events,
				agent_version = coalesce(excluded.agent_version, agent_version), updated_at = excluded.updated_at`,
			i.Provider, i.SettingsFile, i.Binary, string(events), null(i.AgentVersion), i.UpdatedAt.UnixMilli())
		if err != nil {
			return fmt.Errorf("save installation: %w", err)
		}
		return nil
	})
}

// DeleteInstallation forgets the hooks of a settings file.
func (s *Store) DeleteInstallation(ctx context.Context, provider, settingsFile string) error {
	return retryBusy(ctx, func() error {
		_, err := s.db.ExecContext(ctx, "DELETE FROM installations WHERE provider = ? AND settings_file = ?",
			provider, settingsFile)
		if err != nil {
			return fmt.Errorf("delete installation: %w", err)
		}
		return nil
	})
}

// Installations lists what is recorded, by provider and file.
func (s *Store) Installations(ctx context.Context) ([]Installation, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT provider, settings_file, binary, events, agent_version, installed_at, updated_at
		FROM installations ORDER BY provider, settings_file`)
	if err != nil {
		return nil, fmt.Errorf("query installations: %w", err)
	}
	defer rows.Close()
	out := []Installation{}
	for rows.Next() {
		var i Installation
		var events string
		var version sql.NullString
		var installed, updated int64
		if err := rows.Scan(&i.Provider, &i.SettingsFile, &i.Binary, &events, &version, &installed, &updated); err != nil {
			return nil, fmt.Errorf("scan installation: %w", err)
		}
		if err := json.Unmarshal([]byte(events), &i.Events); err != nil {
			return nil, fmt.Errorf("decode events: %w", err)
		}
		i.AgentVersion = version.String
		i.InstalledAt, i.UpdatedAt = time.UnixMilli(installed).UTC(), time.UnixMilli(updated).UTC()
		out = append(out, i)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("query installations: %w", err)
	}
	return out, nil
}
