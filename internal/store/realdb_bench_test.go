package store

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/model"
)

// The benchmarks in this file run the read queries of the MCP tools, the web
// API and the brief on a real database: set SISMO_BENCH_DB to a sismo.db (it
// is copied, never written). They skip otherwise.
//
//	SISMO_BENCH_DB=/path/sismo.db go test -run '^$' -bench RealDB ./internal/store

func openRealDB(b *testing.B) (*Store, time.Time) {
	b.Helper()
	src := os.Getenv("SISMO_BENCH_DB")
	if src == "" {
		b.Skip("SISMO_BENCH_DB not set")
	}
	dst := filepath.Join(b.TempDir(), "sismo.db")
	in, err := os.Open(src)
	if err != nil {
		b.Fatal(err)
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		b.Fatal(err)
	}
	if _, err := io.Copy(out, in); err != nil {
		b.Fatal(err)
	}
	out.Close()
	s, err := Open(dst)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { s.Close() })
	// "now" is the newest article, so the windows hold the data of the run.
	var last int64
	if err := s.db.QueryRow(`SELECT max(published) FROM articles`).Scan(&last); err != nil {
		b.Fatal(err)
	}
	return s, time.UnixMilli(last)
}

func BenchmarkRealDB(b *testing.B) {
	s, now := openRealDB(b)
	ctx := context.Background()
	day := now.Add(-24 * time.Hour)
	cases := []struct {
		name string
		f    func() error
	}{
		{"Events", func() error { _, err := s.Events(ctx, model.EventQuery{Since: day}); return err }},
		{"EventsCountry", func() error { _, err := s.Events(ctx, model.EventQuery{Since: day, Country: "FR"}); return err }},
		{"EventsPlace", func() error { _, err := s.Events(ctx, model.EventQuery{Since: day, Place: "US"}); return err }},
		{"EventsRising", func() error { _, err := s.Events(ctx, model.EventQuery{Since: day, Rising: true}); return err }},
		{"CountEvents", func() error { _, err := s.CountEvents(ctx, day); return err }},
		{"ActiveEvents", func() error { _, err := s.ActiveEvents(ctx, now.Add(-48*time.Hour)); return err }},
		{"Activity", func() error { _, err := s.Activity(ctx, day, time.Hour, 24); return err }},
		{"EventsByOutletCountry", func() error {
			_, err := s.EventsByOutletCountry(ctx, []string{"FR", "BE", "CH"}, day, 20)
			return err
		}},
		{"EventsMatching", func() error {
			_, err := s.EventsMatching(ctx, []string{"Ukraine", "Kyiv", "Zelensky"}, day, 20)
			return err
		}},
		{"Search", func() error { _, err := s.Search(ctx, "election", day, 20); return err }},
		{"CountUnclustered", func() error { _, err := s.CountUnclustered(ctx); return err }},
		{"Event", func() error {
			evs, err := s.Events(ctx, model.EventQuery{Since: day, Limit: 1})
			if err != nil || len(evs) == 0 {
				return err
			}
			_, _, err = s.Event(ctx, evs[0].ID)
			return err
		}},
		{"EventArticles", func() error {
			evs, err := s.Events(ctx, model.EventQuery{Since: day, Limit: 20})
			if err != nil {
				return err
			}
			ids := make([]int64, len(evs))
			for i, e := range evs {
				ids[i] = e.ID
			}
			_, err = s.EventArticles(ctx, ids)
			return err
		}},
		{"StoryEntries", func() error { _, err := s.StoryEntries(ctx, day, false); return err }},
		{"Storylines", func() error { _, err := s.Storylines(ctx, day); return err }},
	}
	for _, c := range cases {
		b.Run(c.name, func(b *testing.B) {
			for b.Loop() {
				if err := c.f(); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
