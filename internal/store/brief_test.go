package store

import (
	"errors"
	"testing"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/model"
)

func TestEventsByOutletCountry(t *testing.T) {
	s, _ := open(t)
	now := time.Now()
	a1, a2, a3 := art(1, "a.example.org", "One", now), art(2, "b.example.org", "One again", now), art(3, "c.example.org", "Two", now)
	a3.Country = "DE"
	added, err := s.AddArticles(ctx, []model.Article{a1, a2, a3})
	if err != nil {
		t.Fatal(err)
	}
	e1 := model.Event{Title: "One", FirstSeen: now, LastSeen: now, Score: 1}
	e2 := model.Event{Title: "Two", FirstSeen: now, LastSeen: now, Score: 9}
	for _, e := range []*model.Event{&e1, &e2} {
		if err := s.SaveEvent(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	for i, id := range []int64{e1.ID, e1.ID, e2.ID} {
		if err := s.Assign(ctx, added[i].ID, id); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.EventsByOutletCountry(ctx, []string{"fr"}, now.Add(-time.Hour), 10)
	if err != nil || len(got) != 1 || got[0].ID != e1.ID || got[0].Local != 2 {
		t.Fatalf("FR: %+v %v", got, err)
	}
	got, _ = s.EventsByOutletCountry(ctx, []string{"FR", "DE"}, now.Add(-time.Hour), 10)
	if len(got) != 2 || got[0].ID != e1.ID {
		t.Fatalf("FR+DE: %+v", got)
	}
}

func TestProfiles(t *testing.T) {
	s, _ := open(t)
	p := Profile{Name: "sam", Country: "FR", Neighbors: true, Interests: []string{"maths", "Formula 1"}, Since: 12 * time.Hour, Per: 3}
	if err := s.SaveProfile(ctx, p); err != nil {
		t.Fatal(err)
	}
	got, err := s.Profile(ctx, "sam")
	if err != nil || got.Country != "FR" || !got.Neighbors || len(got.Interests) != 2 || got.Since != 12*time.Hour || got.Per != 3 || got.Updated.IsZero() {
		t.Fatalf("got %+v %v", got, err)
	}
	if all, _ := s.Profiles(ctx); len(all) != 1 {
		t.Fatalf("list %+v", all)
	}
	if err := s.DeleteProfile(ctx, "sam"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Profile(ctx, "sam"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after delete: %v", err)
	}
}

// Every saver gets the same limits.
func TestProfileNormalized(t *testing.T) {
	in := make([]string, 30)
	for i := range in {
		in[i] = " x "
	}
	in[0] = "  "
	p := Profile{Name: " Sam ", Country: " fr", Per: 99, Interests: in}.Normalized()
	if p.Name != "Sam" || p.Country != "FR" || p.Per != MaxPer || len(p.Interests) != MaxInterests || p.Interests[0] != "x" {
		t.Fatalf("%+v", p)
	}
}
