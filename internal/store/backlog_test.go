package store

import (
	"testing"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/model"
)

// The backlog is the articles in no event, oldest stored first; it survives a
// reopen of the database.
func TestUnclustered(t *testing.T) {
	s, path := open(t)
	now := time.Now()
	added, err := s.AddArticles(ctx, []model.Article{
		art(1, "example.org", "one", now), art(2, "example.org", "two", now), art(3, "example.org", "three", now),
	})
	if err != nil {
		t.Fatal(err)
	}
	ev := model.Event{Title: "e", FirstSeen: now, LastSeen: now}
	if err := s.SaveEvent(ctx, &ev); err != nil {
		t.Fatal(err)
	}
	if err := s.Assign(ctx, added[1].ID, ev.ID); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err := s.Unclustered(ctx, 10)
	if err != nil || len(got) != 2 || got[0].ID != added[0].ID || got[1].ID != added[2].ID || got[0].Title != "one" {
		t.Fatalf("unclustered %+v, %v", got, err)
	}
	if got, _ := s.Unclustered(ctx, 1); len(got) != 1 || got[0].ID != added[0].ID {
		t.Fatalf("limit 1: %+v", got)
	}
	if n, err := s.CountUnclustered(ctx); n != 2 || err != nil {
		t.Fatalf("count %d, %v", n, err)
	}
}
