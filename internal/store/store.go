// Package store keeps sismo's articles and events in one SQLite file
// (modernc.org/sqlite, no CGO). It implements model.Store: articles are
// deduplicated by URL and by source and normalised title, their title and
// summary are indexed for full-text search (FTS5), and events keep their
// centroid as little-endian float32 bytes. Times are UTC unix milliseconds.
//
// The database runs in WAL mode: reads go in parallel, writes are serialised
// by a mutex so that writers never fight over the lock.
package store

import (
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/Alexis-Marcel/sismo/internal/model"
	"github.com/Alexis-Marcel/sismo/internal/news"
	_ "modernc.org/sqlite" // registers the "sqlite" driver
)

// ErrNotFound is returned by Event when no event has that ID.
var ErrNotFound = errors.New("store: not found")

// Store is a model.Store over SQLite. It is safe for concurrent use.
type Store struct {
	db *sql.DB
	mu sync.Mutex // serialises writes
}

var _ model.Store = (*Store)(nil)

// schemaVersion is stored in PRAGMA user_version; bump it with a migration.
const schemaVersion = 3

var migrations = []string{
	// 0 -> 1
	`
CREATE TABLE articles (
	id         INTEGER PRIMARY KEY,
	url        TEXT NOT NULL UNIQUE,
	title      TEXT NOT NULL,
	summary    TEXT NOT NULL DEFAULT '',
	source     TEXT NOT NULL DEFAULT '',
	country    TEXT NOT NULL DEFAULT '',
	lang       TEXT NOT NULL DEFAULT '',
	origin     TEXT NOT NULL DEFAULT '',
	topics     TEXT NOT NULL DEFAULT '[]',
	places     TEXT NOT NULL DEFAULT '[]',
	published  INTEGER NOT NULL,
	fetched    INTEGER NOT NULL,
	event_id   INTEGER NOT NULL DEFAULT 0,
	norm_title TEXT
);
CREATE UNIQUE INDEX articles_source_title ON articles(source, norm_title);
CREATE INDEX articles_event ON articles(event_id);
CREATE INDEX articles_published ON articles(published);

CREATE TABLE events (
	id         INTEGER PRIMARY KEY,
	title      TEXT NOT NULL,
	topic      TEXT NOT NULL DEFAULT '',
	first_seen INTEGER NOT NULL,
	last_seen  INTEGER NOT NULL,
	articles   INTEGER NOT NULL DEFAULT 0,
	sources    INTEGER NOT NULL DEFAULT 0,
	countries  TEXT NOT NULL DEFAULT '[]',
	langs      TEXT NOT NULL DEFAULT '[]',
	places     TEXT NOT NULL DEFAULT '[]',
	score      REAL NOT NULL DEFAULT 0,
	velocity   REAL NOT NULL DEFAULT 0,
	rising     INTEGER NOT NULL DEFAULT 0,
	centroid   BLOB
);
CREATE INDEX events_last_seen ON events(last_seen);
CREATE INDEX events_score ON events(score);

CREATE VIRTUAL TABLE articles_fts USING fts5(
	title, summary, content='articles', content_rowid='id',
	tokenize='unicode61 remove_diacritics 2'
);
CREATE TRIGGER articles_ai AFTER INSERT ON articles BEGIN
	INSERT INTO articles_fts(rowid, title, summary) VALUES (new.id, new.title, new.summary);
END;
CREATE TRIGGER articles_ad AFTER DELETE ON articles BEGIN
	INSERT INTO articles_fts(articles_fts, rowid, title, summary) VALUES ('delete', old.id, old.title, old.summary);
END;
CREATE TRIGGER articles_au AFTER UPDATE OF title, summary ON articles BEGIN
	INSERT INTO articles_fts(articles_fts, rowid, title, summary) VALUES ('delete', old.id, old.title, old.summary);
	INSERT INTO articles_fts(rowid, title, summary) VALUES (new.id, new.title, new.summary);
END;
`,
	// 1 -> 2: indexes for the read paths (measured on a real day's database).
	// events(score, last_seen) serves Events' ORDER BY without a sort;
	// articles(published, country) covers Activity's distinct countries;
	// articles(country, event_id, source) drives EventsByOutletCountry from
	// the few local outlets; articles(event_id, published) orders an event's
	// articles without a sort.
	`
CREATE INDEX events_score_seen ON events(score, last_seen);
CREATE INDEX articles_published_country ON articles(published, country);
CREATE INDEX articles_country_event ON articles(country, event_id, source);
DROP INDEX articles_event;
CREATE INDEX articles_event_published ON articles(event_id, published);
ANALYZE;
`,
	// 2 -> 3: the clusterer's state lives here, not in memory (see cluster.go
	// in this package). Existing articles keep no vector (they were never
	// stored); the index is rebuilt from the active events' centroids by the
	// clusterer's Load.
	`
CREATE TABLE article_vectors (
	article_id INTEGER PRIMARY KEY,
	topic      TEXT NOT NULL DEFAULT '',
	vec        BLOB NOT NULL
);
CREATE TABLE event_index (
	event_id  INTEGER PRIMARY KEY,
	last_seen INTEGER NOT NULL,
	lone      INTEGER NOT NULL DEFAULT 0,
	articles  INTEGER NOT NULL DEFAULT 0,
	norm      REAL NOT NULL DEFAULT 0,
	seed_id   INTEGER NOT NULL DEFAULT 0,
	seed_lang TEXT NOT NULL DEFAULT '',
	title_id  INTEGER NOT NULL DEFAULT 0,
	sketch    BLOB NOT NULL
);
CREATE INDEX event_index_last_seen ON event_index(last_seen);
`,
}

// Open opens (creating it if needed) the database at path and brings its
// schema up to date.
func Open(path string) (*Store, error) {
	q := url.Values{}
	for _, p := range []string{"busy_timeout(10000)", "journal_mode(WAL)", "synchronous(NORMAL)",
		"cache_size(-16000)", "mmap_size(67108864)"} { // temp on disk: a VACUUM or an index build must not copy the database into RAM
		q.Add("_pragma", p)
	}
	db, err := sql.Open("sqlite", "file:"+path+"?"+q.Encode())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4) // each connection has its own page cache
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	// Refresh the planner's statistics when they are stale (cheap when not).
	if _, err := db.Exec(`PRAGMA optimize=0x10002`); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) migrate() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var v int
	if err := s.db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		return fmt.Errorf("store: read schema version: %w", err)
	}
	if v > schemaVersion {
		return fmt.Errorf("store: schema version %d is newer than this program (%d)", v, schemaVersion)
	}
	for ; v < schemaVersion; v++ {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(migrations[v]); err != nil {
			tx.Rollback()
			return fmt.Errorf("store: migrate to %d: %w", v+1, err)
		}
		if _, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, v+1)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// NormTitle is the title used to find duplicates of one outlet: lowercase,
// punctuation dropped (dashes become spaces), spaces collapsed. It is stored
// in a unique index, so it must not change; it is stricter than
// news.CopyKey, which finds the copies of a headline across outlets.
func NormTitle(t string) string {
	var b strings.Builder
	for _, r := range t {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(unicode.ToLower(r))
		case unicode.IsSpace(r) || unicode.Is(unicode.Pd, r):
			b.WriteByte(' ')
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

// AddArticles stores the articles not seen before and returns them with their ID.
func (s *Store) AddArticles(ctx context.Context, arts []model.Article) ([]model.Article, error) {
	if len(arts) == 0 {
		return nil, nil
	}
	var added []model.Article
	err := s.writeTx(ctx, func(tx conn) error {
		added = nil
		st, err := tx.PrepareContext(ctx, `INSERT INTO articles
			(url, title, summary, source, country, lang, origin, topics, places, published, fetched, event_id, norm_title)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT DO NOTHING`)
		if err != nil {
			return err
		}
		defer st.Close()
		for _, a := range arts {
			if a.URL == "" {
				continue
			}
			if a.Fetched.IsZero() {
				a.Fetched = time.Now()
			}
			if a.Published.IsZero() {
				a.Published = a.Fetched
			}
			var norm any // NULL never collides: articles without a title dedupe by URL only
			if n := NormTitle(a.Title); n != "" {
				norm = n
			}
			res, err := st.ExecContext(ctx, a.URL, a.Title, a.Summary, a.Source, a.Country, a.Lang, a.Origin,
				jsonList(a.Topics), jsonList(a.Places), ms(a.Published), ms(a.Fetched), a.EventID, norm)
			if err != nil {
				return fmt.Errorf("store: add %s: %w", a.URL, err)
			}
			if n, _ := res.RowsAffected(); n == 0 {
				continue
			}
			if a.ID, err = res.LastInsertId(); err != nil {
				return err
			}
			a.Published, a.Fetched = a.Published.UTC().Truncate(time.Millisecond), a.Fetched.UTC().Truncate(time.Millisecond)
			added = append(added, a)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return added, nil
}

// SaveEvent inserts the event when its ID is 0 (setting it), else updates it.
func (s *Store) SaveEvent(ctx context.Context, e *model.Event) error {
	args := []any{e.Title, e.Topic, ms(e.FirstSeen), ms(e.LastSeen), e.Articles, e.Sources,
		jsonList(e.Countries), jsonList(e.Langs), jsonList(e.Places), e.Score, e.Velocity, e.Rising,
		encodeVec(e.Centroid)}
	return s.write(ctx, func(c conn) error {
		if e.ID == 0 {
			res, err := c.ExecContext(ctx, `INSERT INTO events
				(title, topic, first_seen, last_seen, articles, sources, countries, langs, places, score, velocity, rising, centroid)
				VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`, args...)
			if err != nil {
				return fmt.Errorf("store: insert event: %w", err)
			}
			e.ID, err = res.LastInsertId()
			return err
		}
		res, err := c.ExecContext(ctx, `UPDATE events SET
			title=?, topic=?, first_seen=?, last_seen=?, articles=?, sources=?, countries=?, langs=?, places=?,
			score=?, velocity=?, rising=?, centroid=? WHERE id=?`, append(args, e.ID)...)
		if err != nil {
			return fmt.Errorf("store: update event %d: %w", e.ID, err)
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return fmt.Errorf("store: event %d: %w", e.ID, ErrNotFound)
		}
		return nil
	})
}

// Assign puts an article in an event.
func (s *Store) Assign(ctx context.Context, articleID, eventID int64) error {
	return s.write(ctx, func(c conn) error {
		res, err := c.ExecContext(ctx, `UPDATE articles SET event_id=? WHERE id=?`, eventID, articleID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return fmt.Errorf("store: article %d: %w", articleID, ErrNotFound)
		}
		return nil
	})
}

const eventCols = `id, title, topic, first_seen, last_seen, articles, sources, countries, langs, places, score, velocity, rising`

// MaxActive bounds the events ActiveEvents returns (and so the memory of a
// reload): the most covered first.
const MaxActive = 50000

// ActiveEvents returns the events seen since then, centroids included: the
// lone ones (one outlet) only if seen within the last 6 hours, and at most
// MaxActive, the most covered first. A weak embedder makes nearly every
// GDELT article its own event; loading them all would take gigabytes.
func (s *Store) ActiveEvents(ctx context.Context, since time.Time) ([]model.Event, error) {
	// "the last 6 hours" counts back from the newest event, not the clock,
	// so a replayed or stopped feed keeps its recent lone events.
	return s.queryEvents(ctx, true, `SELECT `+eventCols+`, centroid FROM events
		WHERE last_seen >= ?
		AND (sources > 1 OR last_seen >= (SELECT MAX(last_seen) FROM events) - ?)
		ORDER BY sources DESC, last_seen DESC LIMIT ?`, ms(since), (6 * time.Hour).Milliseconds(), MaxActive)
}

// CoveredEvents returns the events seen since then that at least minSources
// outlets covered, centroids included, the most covered first.
func (s *Store) CoveredEvents(ctx context.Context, since time.Time, minSources int) ([]model.Event, error) {
	return s.queryEvents(ctx, true, `SELECT `+eventCols+`, centroid FROM events
		WHERE last_seen >= ? AND sources >= ? ORDER BY sources DESC LIMIT ?`, ms(since), minSources, MaxActive)
}

// Events returns the events the query selects, the highest score first.
// Centroids are left out.
func (s *Store) Events(ctx context.Context, q model.EventQuery) ([]model.Event, error) {
	if q.Since.IsZero() {
		q.Since = time.Now().Add(-24 * time.Hour)
	}
	if q.Limit <= 0 {
		q.Limit = 20
	}
	where := []string{"last_seen >= ?"}
	args := []any{ms(q.Since)}
	if q.Topic != "" {
		where, args = append(where, "topic = ?"), append(args, q.Topic)
	}
	if q.Country != "" {
		where = append(where, "EXISTS (SELECT 1 FROM json_each(events.countries) WHERE value = ?)")
		args = append(args, strings.ToUpper(q.Country))
	}
	if q.Place != "" {
		where = append(where, "EXISTS (SELECT 1 FROM json_each(events.places) WHERE value = ?)")
		args = append(args, strings.ToUpper(q.Place))
	}
	if q.Rising {
		where = append(where, "rising = 1")
	}
	args = append(args, q.Limit)
	return s.queryEvents(ctx, false, `SELECT `+eventCols+` FROM events WHERE `+strings.Join(where, " AND ")+
		` ORDER BY score DESC, last_seen DESC LIMIT ?`, args...)
}

// CountEvents counts the events seen (last_seen) since then. It is not part of
// model.Store: a status tool asks for it when the store has it.
func (s *Store) CountEvents(ctx context.Context, since time.Time) (int, error) {
	var n int
	err := s.read(ctx).QueryRowContext(ctx, `SELECT count(*) FROM events WHERE last_seen >= ?`, ms(since)).Scan(&n)
	return n, err
}

// EventsByID returns the events of these ids that exist, without centroids
// nor articles, in no given order; an event merged into another (emptied, last
// seen at the epoch) no longer does. It is not part of model.Store.
func (s *Store) EventsByID(ctx context.Context, ids []int64) ([]model.Event, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	raw, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	return s.queryEvents(ctx, false, `SELECT `+eventCols+` FROM events WHERE id IN (SELECT value FROM json_each(?)) AND last_seen > 0`, string(raw))
}

// Event returns one event (centroid included) and its articles, the earliest first.
func (s *Store) Event(ctx context.Context, id int64) (model.Event, []model.Article, error) {
	evs, err := s.queryEvents(ctx, true, `SELECT `+eventCols+`, centroid FROM events WHERE id = ?`, id)
	if err != nil {
		return model.Event{}, nil, err
	}
	if len(evs) == 0 {
		return model.Event{}, nil, ErrNotFound
	}
	arts, err := s.queryArticles(ctx, `SELECT `+articleCols+` FROM articles WHERE event_id = ? ORDER BY published, id`, id)
	return evs[0], arts, err
}

// EventArticles returns the articles of each of these events, the earliest
// first as Event gives them, in one query, summaries left out: a listing shows
// headlines, not summaries. It is not part of model.Store.
func (s *Store) EventArticles(ctx context.Context, ids []int64) (map[int64][]model.Article, error) {
	out := map[int64][]model.Article{}
	if len(ids) == 0 {
		return out, nil
	}
	raw, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	arts, err := s.queryArticles(ctx, `SELECT `+strings.Replace(articleCols, "summary", "''", 1)+` FROM articles
		WHERE event_id IN (SELECT value FROM json_each(?)) ORDER BY event_id, published, id`, string(raw))
	if err != nil {
		return nil, err
	}
	for _, a := range arts {
		out[a.EventID] = append(out[a.EventID], a)
	}
	return out, nil
}

// Search returns the articles whose title or summary contain every word, the
// newest first, published since then. A limit of 0 means 50.
func (s *Store) Search(ctx context.Context, words string, since time.Time, limit int) ([]model.Article, error) {
	match := ftsQuery(words)
	if match == "" {
		return nil, nil
	}
	if limit <= 0 {
		limit = 50
	}
	return s.queryArticles(ctx, `SELECT `+prefixed("a.", articleCols)+` FROM articles_fts f JOIN articles a ON a.id = f.rowid
		WHERE articles_fts MATCH ? AND a.published >= ? ORDER BY a.published DESC, a.id DESC LIMIT ?`,
		match, ms(since), limit)
}

// ftsQuery turns free words into an FTS5 query matching all of them: each
// word is quoted, so the user's text never reads as FTS syntax.
func ftsQuery(words string) string {
	var terms []string
	for _, w := range news.Words(words) {
		terms = append(terms, `"`+w+`"`)
	}
	return strings.Join(terms, " ")
}

// Prune drops the events last seen before then, and the articles fetched
// before then that no remaining event holds, then compacts the file.
func (s *Store) Prune(ctx context.Context, before time.Time) error {
	t := ms(before)
	err := s.writeTx(ctx, func(tx conn) error {
		// Storylines outlive events, but not the events merged into another:
		// their entries go before the emptied events that mark them do.
		var stories int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'story_events'`).Scan(&stories); err != nil {
			return err
		}
		if stories > 0 {
			if _, err := tx.ExecContext(ctx, `DELETE FROM story_events WHERE event_id IN (SELECT id FROM events WHERE last_seen = 0)`); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM events WHERE last_seen < ?`, t); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM articles WHERE fetched < ?
			AND (event_id = 0 OR event_id NOT IN (SELECT id FROM events))`, t); err != nil {
			return err
		}
		// The clusterer's state of what is gone goes with it.
		if _, err := tx.ExecContext(ctx, `DELETE FROM article_vectors WHERE article_id NOT IN (SELECT id FROM articles)`); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM event_index WHERE event_id NOT IN (SELECT id FROM events)`)
		return err
	})
	if err != nil || s.batchOf(ctx) != nil {
		return err // a batch's transaction is still open: nothing to compact
	}
	_, err = s.Compact(ctx)
	return err
}

// Compact gives the space freed by deletes back: the file is rewritten
// (VACUUM) once more than a quarter of its pages are free, and the WAL is
// checkpointed and truncated in any case, so a long-running server's files
// stay the size of what it keeps. It says whether the file was rewritten.
// Prune calls it; it must not run inside a Batch.
func (s *Store) Compact(ctx context.Context) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var pages, free int64
	if err := s.db.QueryRowContext(ctx, `PRAGMA page_count`).Scan(&pages); err != nil {
		return false, err
	}
	if err := s.db.QueryRowContext(ctx, `PRAGMA freelist_count`).Scan(&free); err != nil {
		return false, err
	}
	vacuum := pages > 0 && free*4 > pages
	if vacuum {
		if _, err := s.db.ExecContext(ctx, `VACUUM`); err != nil {
			return false, fmt.Errorf("store: vacuum: %w", err)
		}
	}
	if _, err := s.db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		return vacuum, fmt.Errorf("store: checkpoint: %w", err)
	}
	return vacuum, nil
}

// Pulse is the world's activity since a time.
type Pulse struct {
	Counts    []int // articles published in each step, the oldest first
	Events    int   // events seen
	Rising    int   // of which rising
	Countries int   // distinct outlet countries of the articles
}

// Activity counts the articles published in each of steps steps of step since
// then, the events seen since then and the countries of the outlets. It is
// not part of model.Store: the web page asks for it.
func (s *Store) Activity(ctx context.Context, since time.Time, step time.Duration, steps int) (Pulse, error) {
	var p Pulse
	from := ms(since)
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(rising), 0) FROM events WHERE last_seen >= ?`, from).
		Scan(&p.Events, &p.Rising); err != nil {
		return p, err
	}
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(DISTINCT country) FROM articles WHERE published >= ? AND country != ''`, from).
		Scan(&p.Countries); err != nil {
		return p, err
	}
	w := step.Milliseconds()
	if w <= 0 || steps <= 0 {
		return p, fmt.Errorf("store: activity: bad step %s or steps %d", step, steps)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT (published - ?) / ?, COUNT(*) FROM articles
		WHERE published >= ? AND published < ? GROUP BY 1`, from, w, from, from+w*int64(steps))
	if err != nil {
		return p, err
	}
	defer rows.Close()
	p.Counts = make([]int, steps)
	for rows.Next() {
		var i int64
		var n int
		if err := rows.Scan(&i, &n); err != nil {
			return p, err
		}
		if i >= 0 && i < int64(steps) {
			p.Counts[i] = n
		}
	}
	return p, rows.Err()
}

const articleCols = `id, url, title, summary, source, country, lang, origin, topics, places, published, fetched, event_id`

func prefixed(p, cols string) string {
	parts := strings.Split(cols, ", ")
	for i := range parts {
		parts[i] = p + parts[i]
	}
	return strings.Join(parts, ", ")
}

func (s *Store) queryArticles(ctx context.Context, query string, args ...any) ([]model.Article, error) {
	rows, err := s.read(ctx).QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Article
	for rows.Next() {
		var a model.Article
		var topics, places string
		var pub, fet int64
		if err := rows.Scan(&a.ID, &a.URL, &a.Title, &a.Summary, &a.Source, &a.Country, &a.Lang, &a.Origin,
			&topics, &places, &pub, &fet, &a.EventID); err != nil {
			return nil, err
		}
		a.Topics, a.Places = parseList(topics), parseList(places)
		a.Published, a.Fetched = fromMs(pub), fromMs(fet)
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) queryEvents(ctx context.Context, centroid bool, query string, args ...any) ([]model.Event, error) {
	rows, err := s.read(ctx).QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Event
	for rows.Next() {
		var e model.Event
		var countries, langs, places string
		var first, last int64
		var blob []byte
		dest := []any{&e.ID, &e.Title, &e.Topic, &first, &last, &e.Articles, &e.Sources,
			&countries, &langs, &places, &e.Score, &e.Velocity, &e.Rising}
		if centroid {
			dest = append(dest, &blob)
		}
		if err := rows.Scan(dest...); err != nil {
			return nil, err
		}
		e.FirstSeen, e.LastSeen = fromMs(first), fromMs(last)
		e.Countries, e.Langs, e.Places = parseList(countries), parseList(langs), parseList(places)
		e.Centroid = decodeVec(blob)
		out = append(out, e)
	}
	return out, rows.Err()
}

func ms(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}

func fromMs(v int64) time.Time {
	if v == 0 {
		return time.Time{}
	}
	return time.UnixMilli(v).UTC()
}

func jsonList(l []string) string {
	if len(l) == 0 {
		return "[]"
	}
	b, _ := json.Marshal(l)
	return string(b)
}

func parseList(s string) []string {
	var l []string
	if s == "" || s == "[]" {
		return nil
	}
	_ = json.Unmarshal([]byte(s), &l)
	return l
}

func encodeVec(v []float32) []byte {
	if len(v) == 0 {
		return nil
	}
	b := make([]byte, 4*len(v))
	for i, f := range v {
		binary.LittleEndian.PutUint32(b[4*i:], math.Float32bits(f))
	}
	return b
}

func decodeVec(b []byte) []float32 {
	if len(b) < 4 {
		return nil
	}
	v := make([]float32, len(b)/4)
	for i := range v {
		v[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[4*i:]))
	}
	return v
}
