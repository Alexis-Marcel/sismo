package store

import (
	"testing"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/model"
	"github.com/Alexis-Marcel/sismo/internal/watch"
)

// Watches and what they matched outlive a restart: a reopened watcher does
// not tell the same story twice.
func TestWatchesPersist(t *testing.T) {
	s, path := open(t)
	at := time.Date(2026, 12, 18, 8, 0, 0, 0, time.UTC)
	ev := model.Event{Title: "MiCA enters into force", Topic: "economy", Sources: 4, FirstSeen: at, LastSeen: at}
	if err := s.SaveEvent(ctx, &ev); err != nil {
		t.Fatal(err)
	}
	arts, err := s.AddArticles(ctx, []model.Article{art(1, "example.org", "La MiCA entre en vigueur", at)})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Assign(ctx, arts[0].ID, ev.ID); err != nil {
		t.Fatal(err)
	}
	clock := func() time.Time { return at }
	ws, err := s.Watches()
	if err != nil {
		t.Fatal(err)
	}
	w, err := watch.New(ctx, s, ws, clock)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Add(ctx, watch.Watch{Name: "fundarr", Query: "MiCA, Ledger", Topic: "economy"}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Add(ctx, watch.Watch{Name: "gone", Query: "x"}); err != nil {
		t.Fatal(err)
	}
	if ok, err := w.Remove(ctx, "gone"); !ok || err != nil {
		t.Fatalf("remove: %v %v", ok, err)
	}
	ev2 := model.Event{Title: "Ledger hacked", Topic: "economy", Sources: 3, FirstSeen: at, LastSeen: at}
	s.SaveEvent(ctx, &ev2)
	var told []int64
	w.OnMatch(func(_ string, ids []int64) { told = append(told, ids...) })
	at = at.Add(time.Minute)
	if err := w.Changed(ctx, []model.Event{ev, ev2}); err != nil {
		t.Fatal(err)
	}
	if len(told) != 1 || told[0] != ev2.ID {
		t.Fatalf("told %v", told) // ev matched at Add already
	}
	s.Close()

	s2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	ws2, err := s2.Watches()
	if err != nil {
		t.Fatal(err)
	}
	w2, err := watch.New(ctx, s2, ws2, clock)
	if err != nil {
		t.Fatal(err)
	}
	list := w2.List()
	if len(list) != 1 || list[0].Query != "MiCA, Ledger" || list[0].MinSources != 3 || list[0].Topic != "economy" || !list[0].Notified.Equal(at) ||
		len(list[0].New) != 1 || list[0].New[0] != ev2.ID {
		t.Fatalf("watches %+v", list)
	}
	ms, err := w2.Matches(ctx, "fundarr")
	if err != nil || len(ms) != 2 || ms[0].EventID != ev2.ID || !ms[0].At.Equal(at) {
		t.Fatalf("matches %+v %v", ms, err)
	}
	told = nil
	w2.OnMatch(func(_ string, ids []int64) { told = append(told, ids...) })
	if err := w2.Changed(ctx, []model.Event{ev, ev2}); err != nil || told != nil {
		t.Fatalf("told again %v %v", told, err)
	}
}
