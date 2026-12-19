package store

import (
	"context"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/model"
)

// The queue is the articles in no event yet (event_id = 0) published inside
// the clusterer's window. An article published before the window never
// enters it again: time only moves forward, so it is skipped for good and
// leaves the database with the retention's prune, like any other.

// queueOrder serves the curated sources before GDELT's mass, then the
// oldest first, so events are told in order.
const queueOrder = ` ORDER BY CASE origin WHEN 'gdelt' THEN 1 ELSE 0 END, published, id`

// Queue returns up to limit articles of the queue: in no event yet,
// published at since or later, curated sources (rss, wiki, hn, arxiv) before
// GDELT, then the oldest first.
func (s *Store) Queue(ctx context.Context, since time.Time, limit int) ([]model.Article, error) {
	return s.queryArticles(ctx, `SELECT `+articleCols+` FROM articles WHERE event_id = 0 AND published >= ?`+queueOrder+` LIMIT ?`, ms(since), limit)
}

// CountQueue counts the queue (articles in no event, published at since or
// later) and the articles in no event skipped for good (published before).
func (s *Store) CountQueue(ctx context.Context, since time.Time) (queued, skipped int, err error) {
	err = s.read(ctx).QueryRowContext(ctx, `SELECT
		coalesce(sum(CASE WHEN published >= ?1 THEN 1 ELSE 0 END), 0),
		coalesce(sum(CASE WHEN published < ?1 THEN 1 ELSE 0 END), 0)
		FROM articles WHERE event_id = 0`, ms(since)).Scan(&queued, &skipped)
	return queued, skipped, err
}
