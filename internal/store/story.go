package store

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/story"
)

// Storylines live in their own tables, created on first use (not in the
// migrations: they outlive the events the store prunes, and stay optional).
const storySchema = `
CREATE TABLE IF NOT EXISTS storylines (
	id         INTEGER PRIMARY KEY,
	title      TEXT NOT NULL,
	topic      TEXT NOT NULL DEFAULT '',
	first_seen INTEGER NOT NULL,
	last_seen  INTEGER NOT NULL,
	events     INTEGER NOT NULL DEFAULT 0,
	sources    INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS storylines_last_seen ON storylines(last_seen);
CREATE TABLE IF NOT EXISTS story_events (
	event_id   INTEGER PRIMARY KEY,
	story_id   INTEGER NOT NULL,
	title      TEXT NOT NULL,
	topic      TEXT NOT NULL DEFAULT '',
	first_seen INTEGER NOT NULL,
	last_seen  INTEGER NOT NULL,
	sources    INTEGER NOT NULL DEFAULT 0,
	countries  TEXT NOT NULL DEFAULT '[]',
	places     TEXT NOT NULL DEFAULT '[]',
	centroid   BLOB
);
CREATE INDEX IF NOT EXISTS story_events_story ON story_events(story_id);
CREATE INDEX IF NOT EXISTS story_events_last_seen ON story_events(last_seen);
`

var _ story.Store = (*Store)(nil)

var storyReady sync.Map // *Store -> struct{}: its story tables exist

func (s *Store) ensureStories(ctx context.Context) error {
	if _, ok := storyReady.Load(s); ok {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.db.ExecContext(ctx, storySchema); err != nil {
		return err
	}
	storyReady.Store(s, struct{}{})
	return nil
}

const storyEntryCols = `event_id, story_id, title, topic, first_seen, last_seen, sources, countries, places`

// StoryEntries returns the storyline entries last seen since then.
func (s *Store) StoryEntries(ctx context.Context, since time.Time, centroids bool) ([]story.Entry, error) {
	return s.queryEntries(ctx, centroids, `last_seen >= ? ORDER BY first_seen, event_id`, ms(since))
}

// SaveStoryEntries inserts or replaces the entries by event id.
func (s *Store) SaveStoryEntries(ctx context.Context, es []story.Entry) error {
	if len(es) == 0 {
		return nil
	}
	if err := s.ensureStories(ctx); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.PrepareContext(ctx, `INSERT OR REPLACE INTO story_events (`+storyEntryCols+`, centroid) VALUES (?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, e := range es {
		if _, err := stmt.ExecContext(ctx, e.EventID, e.StoryID, e.Title, e.Topic, ms(e.FirstSeen), ms(e.LastSeen), e.Sources,
			jsonList(e.Countries), jsonList(e.Places), encodeVec(e.Centroid)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// SaveStoryline inserts the line when its ID is 0, else updates it.
func (s *Store) SaveStoryline(ctx context.Context, l *story.Line) error {
	if err := s.ensureStories(ctx); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	args := []any{l.Title, l.Topic, ms(l.FirstSeen), ms(l.LastSeen), l.Events, l.Sources}
	if l.ID == 0 {
		r, err := s.db.ExecContext(ctx, `INSERT INTO storylines (title, topic, first_seen, last_seen, events, sources) VALUES (?,?,?,?,?,?)`, args...)
		if err != nil {
			return err
		}
		l.ID, err = r.LastInsertId()
		return err
	}
	_, err := s.db.ExecContext(ctx, `UPDATE storylines SET title=?, topic=?, first_seen=?, last_seen=?, events=?, sources=? WHERE id=?`,
		append(args, l.ID)...)
	return err
}

// Storylines returns the lines last seen since then, the latest first.
func (s *Store) Storylines(ctx context.Context, since time.Time) ([]story.Line, error) {
	return s.queryLines(ctx, `WHERE last_seen >= ? ORDER BY last_seen DESC, id`, ms(since))
}

// Storyline returns one line and its entries, without centroids, earliest first.
func (s *Store) Storyline(ctx context.Context, id int64) (story.Line, []story.Entry, error) {
	ls, err := s.queryLines(ctx, `WHERE id = ?`, id)
	if err != nil {
		return story.Line{}, nil, err
	}
	if len(ls) == 0 {
		return story.Line{}, nil, ErrNotFound
	}
	es, err := s.queryEntries(ctx, false, `story_id = ? ORDER BY first_seen, event_id`, id)
	return ls[0], es, err
}

// PruneStories drops the lines last seen before then, and their entries.
func (s *Store) PruneStories(ctx context.Context, before time.Time) error {
	if err := s.ensureStories(ctx); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	t := ms(before)
	if _, err := tx.ExecContext(ctx, `DELETE FROM story_events WHERE story_id IN (SELECT id FROM storylines WHERE last_seen < ?)`, t); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM storylines WHERE last_seen < ?`, t); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) queryLines(ctx context.Context, where string, args ...any) ([]story.Line, error) {
	if err := s.ensureStories(ctx); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, title, topic, first_seen, last_seen, events, sources FROM storylines `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []story.Line
	for rows.Next() {
		var l story.Line
		var first, last int64
		if err := rows.Scan(&l.ID, &l.Title, &l.Topic, &first, &last, &l.Events, &l.Sources); err != nil {
			return nil, err
		}
		l.FirstSeen, l.LastSeen = fromMs(first), fromMs(last)
		out = append(out, l)
	}
	return out, rows.Err()
}

// queryEntries reads the entries cond selects (a condition, then its ORDER
// BY). The entries of events merged into another (emptied: last seen at the
// epoch) are left out: their articles and outlets now count in the event that
// absorbed them, so they would count twice.
func (s *Store) queryEntries(ctx context.Context, centroids bool, cond string, args ...any) ([]story.Entry, error) {
	if err := s.ensureStories(ctx); err != nil {
		return nil, err
	}
	cols := storyEntryCols
	if centroids {
		cols += ", centroid"
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+cols+` FROM story_events
		WHERE event_id NOT IN (SELECT id FROM events WHERE last_seen = 0) AND `+strings.TrimSpace(cond), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []story.Entry
	for rows.Next() {
		var e story.Entry
		var first, last int64
		var countries, places string
		var blob []byte
		dest := []any{&e.EventID, &e.StoryID, &e.Title, &e.Topic, &first, &last, &e.Sources, &countries, &places}
		if centroids {
			dest = append(dest, &blob)
		}
		if err := rows.Scan(dest...); err != nil {
			return nil, err
		}
		e.FirstSeen, e.LastSeen = fromMs(first), fromMs(last)
		e.Countries, e.Places, e.Centroid = parseList(countries), parseList(places), decodeVec(blob)
		out = append(out, e)
	}
	return out, rows.Err()
}
