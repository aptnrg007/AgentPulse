package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Deleted counts what a deletion removed.
type Deleted struct {
	Sessions, Events, Findings, APIRequests int
}

// inTx runs fn in a transaction, again if the database was busy.
func (s *Store) inTx(ctx context.Context, fn func(*sql.Tx) error) error {
	return retryBusy(ctx, func() error {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return fmt.Errorf("begin: %w", err)
		}
		defer tx.Rollback() //nolint:errcheck // a no-op after Commit
		if err := fn(tx); err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit: %w", err)
		}
		return nil
	})
}

func rows(ctx context.Context, tx *sql.Tx, query string, args ...any) (int, error) {
	res, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return 0, fmt.Errorf("delete: %w", err)
	}
	n, err := res.RowsAffected()
	return int(n), err
}

// deleteSession removes a session and everything recorded about it, adding to
// the counts.
func deleteSession(ctx context.Context, tx *sql.Tx, id string, d *Deleted) error {
	steps := []struct {
		count *int
		query string
	}{
		// Before the session, whose deletion would cascade without counting.
		{&d.Findings, "DELETE FROM findings WHERE session_id = ?"},
		{&d.Events, "DELETE FROM events WHERE session_id = ?"},
		{&d.APIRequests, "DELETE FROM api_requests WHERE session_id = ?"},
		{&d.Sessions, "DELETE FROM sessions WHERE id = ?"},
	}
	for _, step := range steps {
		n, err := rows(ctx, tx, step.query, id)
		if err != nil {
			return err
		}
		*step.count += n
	}
	return nil
}

const orphanProjects = "DELETE FROM projects WHERE id NOT IN (SELECT project_id FROM sessions WHERE project_id IS NOT NULL)"

// DeleteSession removes one session, given its whole ID.
func (s *Store) DeleteSession(ctx context.Context, id string) (Deleted, error) {
	var d Deleted
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		d = Deleted{}
		if err := deleteSession(ctx, tx, id, &d); err != nil {
			return err
		}
		_, err := rows(ctx, tx, orphanProjects)
		return err
	})
	return d, err
}

// Clear removes everything recorded.
func (s *Store) Clear(ctx context.Context) (Deleted, error) {
	var d Deleted
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		d = Deleted{}
		for _, step := range []struct {
			count *int
			query string
		}{
			{&d.Findings, "DELETE FROM findings"}, {&d.Events, "DELETE FROM events"},
			{&d.APIRequests, "DELETE FROM api_requests"}, {&d.Sessions, "DELETE FROM sessions"},
			{new(int), "DELETE FROM projects"},
		} {
			n, err := rows(ctx, tx, step.query)
			if err != nil {
				return err
			}
			*step.count = n
		}
		return nil
	})
	return d, err
}

const (
	lastPruneKey  = "last_prune"
	pruneInterval = 24 * time.Hour
	// pruneBatch is how many events one pruning transaction deletes: small
	// enough to commit within a hook's deadline.
	pruneBatch = 500
)

// PruneIfDue deletes sessions with no event since cutoff, and requests older
// than it, unless that was done within a day of now. It works one session at a
// time, so that when ctx ends the progress is kept and the next call continues.
func (s *Store) PruneIfDue(ctx context.Context, now, cutoff time.Time) (Deleted, error) {
	var d Deleted
	var last int64
	err := s.db.QueryRowContext(ctx, "SELECT value FROM meta WHERE key = ?", lastPruneKey).Scan(&last)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return d, fmt.Errorf("read last prune: %w", err)
	}
	// A clock set back must not postpone pruning for long.
	if since := now.Sub(time.UnixMilli(last)); since >= 0 && since < pruneInterval {
		return d, nil
	}

	for {
		var id string
		err := s.db.QueryRowContext(ctx, "SELECT id FROM sessions WHERE last_event_at < ? ORDER BY last_event_at LIMIT 1",
			cutoff.UnixMilli()).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			break
		}
		if err != nil {
			return d, fmt.Errorf("find old sessions: %w", err)
		}
		// A large session goes a batch at a time, so that a caller with a
		// deadline always gets further.
		removed, err := s.deleteEventBatches(ctx, id, cutoff)
		d.Events += removed
		if err != nil {
			return d, err
		}
		step := Deleted{}
		err = s.inTx(ctx, func(tx *sql.Tx) error {
			step = Deleted{}
			// It may have been resumed since it was chosen.
			var still int
			if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM sessions WHERE id = ? AND last_event_at < ?",
				id, cutoff.UnixMilli()).Scan(&still); err != nil || still == 0 {
				return err
			}
			return deleteSession(ctx, tx, id, &step)
		})
		if err != nil {
			return d, err
		}
		d.Sessions += step.Sessions
		d.Events += step.Events
		d.Findings += step.Findings
		d.APIRequests += step.APIRequests
	}

	return d, s.inTx(ctx, func(tx *sql.Tx) error {
		// Requests of sessions that telemetry alone knows about.
		n, err := rows(ctx, tx, "DELETE FROM api_requests WHERE ts < ? AND session_id NOT IN (SELECT id FROM sessions)",
			cutoff.UnixMilli())
		if err != nil {
			return err
		}
		d.APIRequests += n
		if _, err := rows(ctx, tx, orphanProjects); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO meta (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value",
			lastPruneKey, now.UnixMilli())
		return err
	})
}

// Vacuum rebuilds the database so that deleted data is no longer in its files,
// and returns the space.
func (s *Store) Vacuum(ctx context.Context) error {
	// The search index only marks deletions until its segments are merged.
	for _, q := range []string{"INSERT INTO search_index (search_index) VALUES ('optimize')", "VACUUM"} {
		err := retryBusy(ctx, func() error {
			_, err := s.db.ExecContext(ctx, q)
			return err
		})
		if err != nil {
			return fmt.Errorf("vacuum: %w", err)
		}
	}
	// Empty the write-ahead log, which still holds the old pages.
	var busy, logPages, moved int
	if err := s.db.QueryRowContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &logPages, &moved); err != nil {
		return fmt.Errorf("checkpoint: %w", err)
	}
	if busy != 0 {
		return errors.New("vacuum: another process is using the database; stop `agentpulse serve` and try again")
	}
	return nil
}

// deleteEventBatches removes all but a last batch of an old session's events.
func (s *Store) deleteEventBatches(ctx context.Context, id string, cutoff time.Time) (int, error) {
	total := 0
	for {
		n := 0
		err := s.inTx(ctx, func(tx *sql.Tx) error {
			var err error
			n, err = rows(ctx, tx, `DELETE FROM events WHERE seq IN (
				SELECT e.seq FROM events e JOIN sessions s ON s.id = e.session_id
				WHERE e.session_id = ?1 AND s.last_event_at < ?2
					AND (SELECT count(*) FROM (SELECT 1 FROM events WHERE session_id = ?1 LIMIT ?3 + 1)) > ?3
				LIMIT ?3)`, id, cutoff.UnixMilli(), pruneBatch)
			return err
		})
		if err != nil {
			return total, err
		}
		if n == 0 {
			return total, nil
		}
		total += n
	}
}
