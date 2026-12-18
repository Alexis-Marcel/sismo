package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/model"
)

func TestEventsMatching(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "sismo.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Now()
	race, other := &model.Event{Title: "Race", FirstSeen: now, LastSeen: now}, &model.Event{Title: "Other", FirstSeen: now, LastSeen: now}
	for _, e := range []*model.Event{race, other} {
		if err := st.SaveEvent(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	f1 := race.ID
	arts := []model.Article{
		{URL: "https://example.org/1", Title: "Verstappen wins the Grand Prix", Summary: "", Published: now, Fetched: now, Source: "example.org"},
		{URL: "https://example.org/2", Title: "La Formule 1 à Abou Dhabi", Published: now, Fetched: now, Source: "example.org"},
		{URL: "https://example.org/3", Title: "Le grand marché de Noël", Summary: "Formule 1 en bas", Published: now, Fetched: now, Source: "example.org"},
		{URL: "https://example.org/4", Title: "F1rst steps of a startup", Published: now, Fetched: now, Source: "example.org"},
	}
	saved, err := st.AddArticles(ctx, arts)
	if err != nil || len(saved) != 4 {
		t.Fatal(saved, err)
	}
	for i, a := range saved {
		ev := other.ID
		if i < 2 {
			ev = f1
		}
		if err := st.Assign(ctx, a.ID, ev); err != nil {
			t.Fatal(err)
		}
	}
	got, err := st.EventsMatching(ctx, []string{"Formula 1", "F1", "Formule 1", "Grand Prix", "Verstappen", `"x" OR (`}, now.Add(-time.Hour), 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].EventID != f1 || got[0].Hits != 2 {
		t.Fatalf("got %+v, want event %d with 2 hits (titles only, whole words)", got, f1)
	}
	if got, _ := st.EventsMatching(ctx, []string{" ", "!"}, now.Add(-time.Hour), 10); len(got) != 0 {
		t.Fatalf("empty aliases matched %+v", got)
	}
}
