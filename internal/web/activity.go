package web

import (
	"context"
	"database/sql"
	"net/url"
	"time"

	_ "modernc.org/sqlite" // registers the "sqlite" driver
)

// SQLActivity counts articles straight from sismo's SQLite file, over a
// read-only connection of its own: model.Store has no such query.
type SQLActivity struct{ db *sql.DB }

// OpenActivity opens the database at path read-only.
func OpenActivity(path string) (*SQLActivity, error) {
	q := url.Values{}
	q.Set("mode", "ro")
	q.Add("_pragma", "busy_timeout(5000)")
	db, err := sql.Open("sqlite", "file:"+path+"?"+q.Encode())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(2)
	return &SQLActivity{db: db}, nil
}

// Close closes the connection.
func (a *SQLActivity) Close() error { return a.db.Close() }

// Activity counts the articles published in each step since then (the store
// keeps times as unix milliseconds), and the events seen since then.
func (a *SQLActivity) Activity(ctx context.Context, since time.Time, step time.Duration, steps int) (Pulse, error) {
	var p Pulse
	from := since.UnixMilli()
	if err := a.db.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(rising), 0) FROM events WHERE last_seen >= ?`, from).
		Scan(&p.Events, &p.Rising); err != nil {
		return p, err
	}
	if err := a.db.QueryRowContext(ctx, `SELECT COUNT(DISTINCT country) FROM articles WHERE published >= ? AND country != ''`, from).
		Scan(&p.Countries); err != nil {
		return p, err
	}
	var err error
	p.Counts, err = a.counts(ctx, from, step.Milliseconds(), steps)
	return p, err
}

func (a *SQLActivity) counts(ctx context.Context, from, w int64, steps int) ([]int, error) {
	rows, err := a.db.QueryContext(ctx, `SELECT (published - ?) / ?, COUNT(*) FROM articles
		WHERE published >= ? AND published < ? GROUP BY 1`, from, w, from, from+w*int64(steps))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]int, steps)
	for rows.Next() {
		var i int64
		var n int
		if err := rows.Scan(&i, &n); err != nil {
			return nil, err
		}
		if i >= 0 && i < int64(steps) {
			out[i] = n
		}
	}
	return out, rows.Err()
}
