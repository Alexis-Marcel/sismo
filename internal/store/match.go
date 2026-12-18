package store

import (
	"context"
	"strings"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/news"
)

// EventHits is an event and how many of its articles match.
type EventHits struct {
	EventID int64
	Hits    int
}

// EventsMatching returns the events whose articles, published since then,
// hold any of these aliases as whole words (several words make a phrase) in
// their title, the most matching articles first. It is not part of
// model.Store: the briefing asks for it when the store has it.
func (s *Store) EventsMatching(ctx context.Context, aliases []string, since time.Time, limit int) ([]EventHits, error) {
	match := aliasQuery(aliases)
	if match == "" {
		return nil, nil
	}
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.read(ctx).QueryContext(ctx, `SELECT a.event_id, count(*) AS hits FROM articles_fts f
		JOIN articles a ON a.id = f.rowid
		WHERE articles_fts MATCH ? AND a.event_id > 0 AND a.published >= ?
		GROUP BY a.event_id ORDER BY hits DESC, a.event_id DESC LIMIT ?`, match, ms(since), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []EventHits
	for rows.Next() {
		var h EventHits
		if err := rows.Scan(&h.EventID, &h.Hits); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// aliasQuery is an FTS5 query matching any alias in the title column: each
// alias is one quoted phrase, so the caller's text never reads as syntax.
func aliasQuery(aliases []string) string {
	var phrases []string
	for _, a := range aliases {
		if w := news.Words(a); len(w) > 0 {
			phrases = append(phrases, `"`+strings.Join(w, " ")+`"`)
		}
	}
	if len(phrases) == 0 {
		return ""
	}
	return "title : (" + strings.Join(phrases, " OR ") + ")"
}
