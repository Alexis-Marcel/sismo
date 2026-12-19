package store

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"math"
	"strings"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/model"
)

// The clusterer keeps its state here, not in memory (docs/design.md):
//
//   - article_vectors: each clustered article's (centred) vector, quantised
//     to one signed byte per dimension with a float32 scale, and the topic it
//     votes for;
//   - event_index: the events still open to newcomers, with what the
//     clusterer needs to extend them (the length of the sum of their member
//     vectors, their seed article, their headline's article) and a sketch of
//     their centroid (random-hyperplane bits) it scans for candidates.
//
// Everything else the clusterer derives (outlets, countries, languages,
// places, topic votes, arrivals) is read back from the articles of the events
// a batch touched.

// Vector is an article's vector as the clusterer saves it.
type Vector struct {
	ArticleID int64
	Topic     string // the topic prototype the vector is closest to
	Vec       []float32
}

// IndexEntry is an event open to newcomers, as the clusterer indexes it.
type IndexEntry struct {
	EventID  int64
	LastSeen time.Time
	Lone     bool    // one outlet: leaves the index sooner
	Articles int     // articles in the event
	Norm     float64 // length of the sum of its member vectors
	SeedID   int64   // its first article, 0 when unknown (an index rebuilt from centroids)
	SeedLang string
	TitleID  int64  // the article whose headline is the event's title, 0 when unknown
	Sketch   []byte // sign bits of the centroid against fixed hyperplanes
}

// Indexed is an indexed event with its entry.
type Indexed struct {
	Event model.Event // centroid included when asked for
	Entry IndexEntry
}

// Member is a member article's vector and language.
type Member struct {
	ID   int64
	Lang string
	Vec  []float32
}

// quantise packs a vector as a float32 scale followed by one int8 per value:
// 4 + n bytes in place of 4n, the cosine off by about 1e-3.
func quantise(v []float32) []byte {
	var m float32
	for _, x := range v {
		m = max(m, float32(math.Abs(float64(x))))
	}
	b := make([]byte, 4+len(v))
	scale := m / 127
	binary.LittleEndian.PutUint32(b, math.Float32bits(scale))
	if scale == 0 {
		return b
	}
	for i, x := range v {
		b[4+i] = byte(int8(math.Round(float64(x / scale))))
	}
	return b
}

func dequantise(b []byte) []float32 {
	if len(b) < 4 {
		return nil
	}
	scale := math.Float32frombits(binary.LittleEndian.Uint32(b))
	v := make([]float32, len(b)-4)
	for i := range v {
		v[i] = float32(int8(b[4+i])) * scale
	}
	return v
}

// SaveVectors stores (or replaces) the articles' vectors.
func (s *Store) SaveVectors(ctx context.Context, vs []Vector) error {
	if len(vs) == 0 {
		return nil
	}
	return s.writeTx(ctx, func(c conn) error {
		st, err := c.PrepareContext(ctx, `INSERT OR REPLACE INTO article_vectors (article_id, topic, vec) VALUES (?,?,?)`)
		if err != nil {
			return err
		}
		defer st.Close()
		for _, v := range vs {
			if _, err := st.ExecContext(ctx, v.ArticleID, v.Topic, quantise(v.Vec)); err != nil {
				return err
			}
		}
		return nil
	})
}

// Vectors returns the saved vectors of these articles, with their language;
// those without one are left out.
func (s *Store) Vectors(ctx context.Context, ids []int64) (map[int64]Member, error) {
	out := map[int64]Member{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.read(ctx).QueryContext(ctx, `SELECT v.article_id, a.lang, v.vec FROM article_vectors v
		JOIN articles a ON a.id = v.article_id WHERE v.article_id IN (SELECT value FROM json_each(?))`, idList(ids))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var m Member
		var b []byte
		if err := rows.Scan(&m.ID, &m.Lang, &b); err != nil {
			return nil, err
		}
		m.Lang, m.Vec = strings.ToLower(m.Lang), dequantise(b)
		out[m.ID] = m
	}
	return out, rows.Err()
}

// Members returns the vectors of an event's first articles (by publication)
// that have one, at most limit.
func (s *Store) Members(ctx context.Context, eventID int64, limit int) ([]Member, error) {
	rows, err := s.read(ctx).QueryContext(ctx, `SELECT a.id, a.lang, v.vec FROM articles a
		JOIN article_vectors v ON v.article_id = a.id
		WHERE a.event_id = ? ORDER BY a.published, a.id LIMIT ?`, eventID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Member
	for rows.Next() {
		var m Member
		var b []byte
		if err := rows.Scan(&m.ID, &m.Lang, &b); err != nil {
			return nil, err
		}
		m.Lang = strings.ToLower(m.Lang)
		m.Vec = dequantise(b)
		out = append(out, m)
	}
	return out, rows.Err()
}

// EachMember calls fn with each article of an event (summary left out) and
// the topic its vector voted for ("" without a vector), the earliest
// published first. fn must not use the store.
func (s *Store) EachMember(ctx context.Context, eventID int64, fn func(a model.Article, topic string) error) error {
	rows, err := s.read(ctx).QueryContext(ctx, `SELECT a.id, a.title, a.source, a.country, a.lang, a.topics, a.places,
		a.published, a.fetched, COALESCE(v.topic, '') FROM articles a LEFT JOIN article_vectors v ON v.article_id = a.id
		WHERE a.event_id = ? ORDER BY a.published, a.id`, eventID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		a := model.Article{EventID: eventID}
		var topics, places, topic string
		var pub, fet int64
		if err := rows.Scan(&a.ID, &a.Title, &a.Source, &a.Country, &a.Lang, &topics, &places, &pub, &fet, &topic); err != nil {
			return err
		}
		a.Topics, a.Places = parseList(topics), parseList(places)
		a.Published, a.Fetched = fromMs(pub), fromMs(fet)
		if err := fn(a, topic); err != nil {
			return err
		}
	}
	return rows.Err()
}

// AssignAll puts each article (key) in its event (value).
func (s *Store) AssignAll(ctx context.Context, to map[int64]int64) error {
	if len(to) == 0 {
		return nil
	}
	return s.writeTx(ctx, func(c conn) error {
		st, err := c.PrepareContext(ctx, `UPDATE articles SET event_id=? WHERE id=?`)
		if err != nil {
			return err
		}
		defer st.Close()
		for a, e := range to {
			if _, err := st.ExecContext(ctx, e, a); err != nil {
				return err
			}
		}
		return nil
	})
}

// MoveArticles puts every article of one event in another.
func (s *Store) MoveArticles(ctx context.Context, from, to int64) error {
	return s.write(ctx, func(c conn) error {
		_, err := c.ExecContext(ctx, `UPDATE articles SET event_id=? WHERE event_id=?`, to, from)
		return err
	})
}

// SaveIndex adds or replaces index entries.
func (s *Store) SaveIndex(ctx context.Context, es []IndexEntry) error {
	if len(es) == 0 {
		return nil
	}
	return s.writeTx(ctx, func(c conn) error {
		st, err := c.PrepareContext(ctx, `INSERT OR REPLACE INTO event_index
			(event_id, last_seen, lone, articles, norm, seed_id, seed_lang, title_id, sketch) VALUES (?,?,?,?,?,?,?,?,?)`)
		if err != nil {
			return err
		}
		defer st.Close()
		for _, e := range es {
			if _, err := st.ExecContext(ctx, e.EventID, ms(e.LastSeen), e.Lone, e.Articles, e.Norm,
				e.SeedID, e.SeedLang, e.TitleID, e.Sketch); err != nil {
				return err
			}
		}
		return nil
	})
}

// DropIndex takes events out of the index.
func (s *Store) DropIndex(ctx context.Context, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	return s.write(ctx, func(c conn) error {
		_, err := c.ExecContext(ctx, `DELETE FROM event_index WHERE event_id IN (SELECT value FROM json_each(?))`, idList(ids))
		return err
	})
}

// PruneIndex takes out of the index the events last seen before then, and
// the lone ones last seen before loneBefore.
func (s *Store) PruneIndex(ctx context.Context, before, loneBefore time.Time) error {
	return s.write(ctx, func(c conn) error {
		_, err := c.ExecContext(ctx, `DELETE FROM event_index WHERE last_seen < ? OR (lone AND last_seen < ?)`,
			ms(before), ms(loneBefore))
		return err
	})
}

// IndexSize counts the indexed events.
func (s *Store) IndexSize(ctx context.Context) (int, error) {
	var n int
	err := s.read(ctx).QueryRowContext(ctx, `SELECT count(*) FROM event_index`).Scan(&n)
	return n, err
}

// ScanIndex calls fn with each indexed event of at least minArticles
// articles seen since then, and its sketch. The sketch is only valid during
// the call; fn must not use the store.
func (s *Store) ScanIndex(ctx context.Context, since time.Time, minArticles int, fn func(id int64, sketch []byte)) error {
	rows, err := s.read(ctx).QueryContext(ctx, `SELECT event_id, sketch FROM event_index WHERE last_seen >= ? AND articles >= ?`,
		ms(since), minArticles)
	if err != nil {
		return err
	}
	defer rows.Close()
	var raw sqlRaw
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id, &raw); err != nil {
			return err
		}
		fn(id, raw)
	}
	return rows.Err()
}

// sqlRaw scans a blob without the copy []byte gets: the scan of the whole
// index would otherwise allocate a sketch per row.
type sqlRaw []byte

func (r *sqlRaw) Scan(v any) error {
	switch b := v.(type) {
	case []byte:
		*r = append((*r)[:0], b...)
	case nil:
		*r = (*r)[:0]
	}
	return nil
}

const indexedCols = `e.id, e.title, e.topic, e.first_seen, e.last_seen, e.articles, e.sources, e.countries, e.langs, e.places,
	e.score, e.velocity, e.rising, i.last_seen, i.lone, i.articles, i.norm, i.seed_id, i.seed_lang, i.title_id, i.sketch`

// Indexed returns the indexed events among these ids, centroids included.
func (s *Store) Indexed(ctx context.Context, ids []int64) ([]Indexed, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	return s.queryIndexed(ctx, true, `SELECT `+indexedCols+`, e.centroid FROM event_index i JOIN events e ON e.id = i.event_id
		WHERE i.event_id IN (SELECT value FROM json_each(?))`, idList(ids))
}

// IndexPage returns up to limit indexed events whose id is above after, by
// id, without centroids: a walk over the index a page at a time.
func (s *Store) IndexPage(ctx context.Context, after int64, limit int) ([]Indexed, error) {
	return s.queryIndexed(ctx, false, `SELECT `+indexedCols+` FROM event_index i JOIN events e ON e.id = i.event_id
		WHERE i.event_id > ? ORDER BY i.event_id LIMIT ?`, after, limit)
}

func (s *Store) queryIndexed(ctx context.Context, centroid bool, query string, args ...any) ([]Indexed, error) {
	rows, err := s.read(ctx).QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Indexed
	for rows.Next() {
		var x Indexed
		e, ie := &x.Event, &x.Entry
		var countries, langs, places string
		var first, last, ilast int64
		var blob []byte
		dest := []any{&e.ID, &e.Title, &e.Topic, &first, &last, &e.Articles, &e.Sources, &countries, &langs, &places,
			&e.Score, &e.Velocity, &e.Rising, &ilast, &ie.Lone, &ie.Articles, &ie.Norm, &ie.SeedID, &ie.SeedLang, &ie.TitleID, &ie.Sketch}
		if centroid {
			dest = append(dest, &blob)
		}
		if err := rows.Scan(dest...); err != nil {
			return nil, err
		}
		e.FirstSeen, e.LastSeen, ie.LastSeen = fromMs(first), fromMs(last), fromMs(ilast)
		e.Countries, e.Langs, e.Places = parseList(countries), parseList(langs), parseList(places)
		e.Centroid = decodeVec(blob)
		ie.EventID = e.ID
		out = append(out, x)
	}
	return out, rows.Err()
}

// EventsPage returns up to limit events seen since then whose id is above
// after, by id, centroids included: a walk over the active events a page at
// a time (the clusterer rebuilds its index with it).
func (s *Store) EventsPage(ctx context.Context, since time.Time, after int64, limit int) ([]model.Event, error) {
	return s.queryEvents(ctx, true, `SELECT `+eventCols+`, centroid FROM events
		WHERE id > ? AND last_seen >= ? ORDER BY id LIMIT ?`, after, ms(since), limit)
}

// RecentTitles calls fn with the outlet and title of the articles published
// since then, at most limit, the newest first.
func (s *Store) RecentTitles(ctx context.Context, since time.Time, limit int, fn func(source, title string)) error {
	rows, err := s.read(ctx).QueryContext(ctx, `SELECT source, title FROM articles WHERE published >= ?
		ORDER BY published DESC LIMIT ?`, ms(since), limit)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var src, title string
		if err := rows.Scan(&src, &title); err != nil {
			return err
		}
		fn(src, title)
	}
	return rows.Err()
}

func idList(ids []int64) string {
	b, _ := json.Marshal(ids)
	return string(b)
}

// UpdateScores saves the score, velocity and rising flag of these events.
func (s *Store) UpdateScores(ctx context.Context, es []model.Event) error {
	if len(es) == 0 {
		return nil
	}
	return s.writeTx(ctx, func(c conn) error {
		st, err := c.PrepareContext(ctx, `UPDATE events SET score=?, velocity=?, rising=? WHERE id=?`)
		if err != nil {
			return err
		}
		defer st.Close()
		for _, e := range es {
			if _, err := st.ExecContext(ctx, e.Score, e.Velocity, e.Rising, e.ID); err != nil {
				return err
			}
		}
		return nil
	})
}
