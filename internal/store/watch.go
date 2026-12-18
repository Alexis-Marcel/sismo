package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/watch"
)

// watchSchema holds the watches and what they matched. Its tables stand
// apart from the migrated schema: they are made when first asked for.
const watchSchema = `
CREATE TABLE IF NOT EXISTS watches (
	name        TEXT PRIMARY KEY,
	query       TEXT NOT NULL,
	topic       TEXT NOT NULL DEFAULT '',
	place       TEXT NOT NULL DEFAULT '',
	min_sources INTEGER NOT NULL,
	created     INTEGER NOT NULL,
	notified    INTEGER NOT NULL DEFAULT 0,
	new_ids     TEXT NOT NULL DEFAULT '[]'
);
CREATE TABLE IF NOT EXISTS watch_matches (
	watch    TEXT NOT NULL,
	event_id INTEGER NOT NULL,
	at       INTEGER NOT NULL,
	PRIMARY KEY (watch, event_id)
);
CREATE INDEX IF NOT EXISTS watch_matches_at ON watch_matches(watch, at);
`

// matchRetention is how long a watch remembers what it matched.
const matchRetention = 14 * 24 * time.Hour

// Watches is the watch.Store of this database; it makes its tables if needed.
func (s *Store) Watches() (watch.Store, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.db.Exec(watchSchema); err != nil {
		return nil, fmt.Errorf("store: watch tables: %w", err)
	}
	return watchStore{s}, nil
}

type watchStore struct{ s *Store }

func (w watchStore) Watches(ctx context.Context) ([]watch.Watch, error) {
	rows, err := w.s.db.QueryContext(ctx, `SELECT name, query, topic, place, min_sources, created, notified, new_ids FROM watches ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []watch.Watch
	for rows.Next() {
		var x watch.Watch
		var created, notified int64
		var ids string
		if err := rows.Scan(&x.Name, &x.Query, &x.Topic, &x.Place, &x.MinSources, &created, &notified, &ids); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(ids), &x.New); err != nil {
			return nil, fmt.Errorf("store: watch %s: %w", x.Name, err)
		}
		x.Created, x.Notified = fromMs(created), fromMs(notified)
		out = append(out, x)
	}
	return out, rows.Err()
}

func (w watchStore) PutWatch(ctx context.Context, x watch.Watch) error {
	w.s.mu.Lock()
	defer w.s.mu.Unlock()
	_, err := w.s.db.ExecContext(ctx, `INSERT INTO watches (name, query, topic, place, min_sources, created, notified)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(name) DO UPDATE SET query = excluded.query, topic = excluded.topic, place = excluded.place,
			min_sources = excluded.min_sources`,
		x.Name, x.Query, x.Topic, x.Place, x.MinSources, ms(x.Created), ms(x.Notified))
	return err
}

func (w watchStore) DeleteWatch(ctx context.Context, name string) (bool, error) {
	w.s.mu.Lock()
	defer w.s.mu.Unlock()
	tx, err := w.s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `DELETE FROM watches WHERE name = ?`, name)
	if err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM watch_matches WHERE watch = ?`, name); err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, tx.Commit()
}

func (w watchStore) AddMatches(ctx context.Context, name string, ids []int64, at time.Time, notified bool) ([]int64, error) {
	w.s.mu.Lock()
	defer w.s.mu.Unlock()
	tx, err := w.s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var added []int64
	for _, id := range ids {
		res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO watch_matches (watch, event_id, at) VALUES (?, ?, ?)`, name, id, ms(at))
		if err != nil {
			return nil, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			added = append(added, id)
		}
	}
	if notified && len(added) > 0 {
		raw, err := json.Marshal(added)
		if err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE watches SET notified = ?, new_ids = ? WHERE name = ?`, ms(at), string(raw), name); err != nil {
			return nil, err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM watch_matches WHERE at < ?`, ms(at.Add(-matchRetention))); err != nil {
		return nil, err
	}
	return added, tx.Commit()
}

func (w watchStore) Matches(ctx context.Context, name string, since time.Time) ([]watch.Match, error) {
	rows, err := w.s.db.QueryContext(ctx, `SELECT event_id, at FROM watch_matches WHERE watch = ? AND at >= ?
		ORDER BY at DESC, event_id DESC`, name, ms(since))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []watch.Match
	for rows.Next() {
		var m watch.Match
		var at int64
		if err := rows.Scan(&m.EventID, &at); err != nil {
			return nil, err
		}
		m.At = fromMs(at)
		out = append(out, m)
	}
	return out, rows.Err()
}
