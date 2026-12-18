package store

import (
	"context"

	"github.com/Alexis-Marcel/sismo/internal/model"
)

// Unclustered returns up to limit articles that are in no event yet (event_id
// 0), oldest stored first: the backlog left while the embedder was down.
func (s *Store) Unclustered(ctx context.Context, limit int) ([]model.Article, error) {
	return s.queryArticles(ctx, `SELECT `+articleCols+` FROM articles WHERE event_id = 0 ORDER BY id LIMIT ?`, limit)
}

// CountUnclustered counts the articles in no event yet.
func (s *Store) CountUnclustered(ctx context.Context) (int, error) {
	var n int
	err := s.read(ctx).QueryRowContext(ctx, `SELECT count(*) FROM articles WHERE event_id = 0`).Scan(&n)
	return n, err
}
