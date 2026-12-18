package store

import (
	"reflect"
	"testing"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/model"
	"github.com/Alexis-Marcel/sismo/internal/story"
)

func TestStorylines(t *testing.T) {
	s, path := open(t)
	now := time.Date(2026, 12, 18, 8, 0, 0, 0, time.UTC)
	l := story.Line{Title: "Strike", Topic: "politics", FirstSeen: now.Add(-48 * time.Hour), LastSeen: now, Events: 2, Sources: 13}
	if err := s.SaveStoryline(ctx, &l); err != nil || l.ID == 0 {
		t.Fatalf("save: %v %d", err, l.ID)
	}
	es := []story.Entry{
		{EventID: 7, StoryID: l.ID, Title: "Strike begins", Topic: "politics", FirstSeen: now.Add(-48 * time.Hour), LastSeen: now.Add(-40 * time.Hour),
			Sources: 10, Countries: []string{"FR"}, Places: []string{"FR"}, Centroid: []float32{1, 0}},
		{EventID: 9, StoryID: l.ID, Title: "Strike goes on", Topic: "politics", FirstSeen: now.Add(-2 * time.Hour), LastSeen: now,
			Sources: 3, Countries: []string{"BE", "FR"}, Places: []string{"FR"}, Centroid: []float32{0, 1}},
	}
	if err := s.SaveStoryEntries(ctx, es); err != nil {
		t.Fatal(err)
	}
	es[1].Sources = 5 // a later snapshot replaces the entry
	if err := s.SaveStoryEntries(ctx, es[1:]); err != nil {
		t.Fatal(err)
	}
	got, err := s.StoryEntries(ctx, now.Add(-time.Hour), true)
	if err != nil || len(got) != 1 || !reflect.DeepEqual(got[0], es[1]) {
		t.Fatalf("entries since: %v\n got %+v\nwant %+v", err, got, es[1:])
	}
	gl, ges, err := s.Storyline(ctx, l.ID)
	if err != nil || !reflect.DeepEqual(gl, l) || len(ges) != 2 || ges[0].EventID != 7 || ges[0].Centroid != nil {
		t.Fatalf("storyline: %v %+v %+v", err, gl, ges)
	}
	l.Title = "Strike, day 3"
	if err := s.SaveStoryline(ctx, &l); err != nil {
		t.Fatal(err)
	}
	ls, err := s.Storylines(ctx, now.Add(-time.Hour))
	if err != nil || len(ls) != 1 || ls[0].Title != "Strike, day 3" {
		t.Fatalf("lines: %v %+v", err, ls)
	}
	if _, _, err := s.Storyline(ctx, 999); err != ErrNotFound {
		t.Fatalf("missing: %v", err)
	}

	// The tables survive a reopen, and pruning drops lines and entries.
	s.Close()
	s2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	if ls, err := s2.Storylines(ctx, time.Time{}); err != nil || len(ls) != 1 {
		t.Fatalf("reopen: %v %+v", err, ls)
	}
	if err := s2.PruneStories(ctx, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if es, err := s2.StoryEntries(ctx, time.Time{}, false); err != nil || len(es) != 0 {
		t.Fatalf("pruned: %v %+v", err, es)
	}
}

// An event merged into another (emptied, last seen at the epoch) leaves its
// storyline: its outlets now count in the event that absorbed it.
func TestStoryEntriesLeaveMergedEvents(t *testing.T) {
	s, _ := open(t)
	now := time.Date(2026, 12, 18, 8, 0, 0, 0, time.UTC)
	keep := model.Event{Title: "Strike", FirstSeen: now.Add(-3 * time.Hour), LastSeen: now, Articles: 9, Sources: 8}
	gone := model.Event{Title: "Strike, again", FirstSeen: now.Add(-2 * time.Hour), LastSeen: now, Articles: 4, Sources: 4}
	for _, e := range []*model.Event{&keep, &gone} {
		if err := s.SaveEvent(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	l := story.Line{Title: "Strike", FirstSeen: now.Add(-3 * time.Hour), LastSeen: now}
	if err := s.SaveStoryline(ctx, &l); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveStoryEntries(ctx, []story.Entry{
		{EventID: keep.ID, StoryID: l.ID, Title: keep.Title, FirstSeen: keep.FirstSeen, LastSeen: now, Sources: 8},
		{EventID: gone.ID, StoryID: l.ID, Title: gone.Title, FirstSeen: gone.FirstSeen, LastSeen: now, Sources: 4},
	}); err != nil {
		t.Fatal(err)
	}
	gone.Articles, gone.Sources = 0, 0
	gone.FirstSeen, gone.LastSeen = time.Unix(0, 0).UTC(), time.Unix(0, 0).UTC() // merged away
	if err := s.SaveEvent(ctx, &gone); err != nil {
		t.Fatal(err)
	}
	es, err := s.StoryEntries(ctx, now.Add(-time.Hour), true)
	if err != nil || len(es) != 1 || es[0].EventID != keep.ID {
		t.Fatalf("entries: %v %+v", err, es)
	}
	if _, es, err := s.Storyline(ctx, l.ID); err != nil || len(es) != 1 || es[0].EventID != keep.ID {
		t.Fatalf("storyline: %v %+v", err, es)
	}
	// Pruning drops the emptied event first: its entry must not come back.
	if err := s.Prune(ctx, now.Add(-24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, es, err := s.Storyline(ctx, l.ID); err != nil || len(es) != 1 || es[0].EventID != keep.ID {
		t.Fatalf("storyline after prune: %v %+v", err, es)
	}
}
