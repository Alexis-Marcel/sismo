package store

import (
	"testing"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/model"
)

// The queue serves curated sources before GDELT, then the oldest first, and
// leaves out what was fetched before the window.
func TestQueueOrder(t *testing.T) {
	s, _ := open(t)
	now := time.Now()
	gdelt := func(a model.Article) model.Article { a.Origin = "gdelt"; return a }
	waited := func(a model.Article) model.Article { a.Published = now; return a } // fetched long ago
	added, err := s.AddArticles(ctx, []model.Article{
		gdelt(art(1, "g.example.org", "gdelt old", now.Add(-2*time.Hour))),
		art(2, "r.example.org", "rss new", now),
		art(3, "r.example.org", "rss older", now.Add(-time.Hour)),
		waited(art(4, "r.example.org", "rss waited too long", now.Add(-72*time.Hour))),
	})
	if err != nil || len(added) != 4 {
		t.Fatal(err)
	}
	since := now.Add(-48 * time.Hour)
	got, err := s.Queue(ctx, since, 10)
	if err != nil {
		t.Fatal(err)
	}
	var titles []string
	for _, a := range got {
		titles = append(titles, a.Title)
	}
	if len(titles) != 3 || titles[0] != "rss older" || titles[1] != "rss new" || titles[2] != "gdelt old" {
		t.Fatalf("queue %q", titles)
	}
	if got, _ := s.Queue(ctx, since, 1); len(got) != 1 || got[0].Title != "rss older" {
		t.Fatalf("limit 1: %+v", got)
	}
	queued, skipped, err := s.CountQueue(ctx, since)
	if err != nil || queued != 3 || skipped != 1 {
		t.Fatalf("count %d %d %v", queued, skipped, err)
	}
}
