package brief

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/model"
	"github.com/Alexis-Marcel/sismo/internal/store"
)

// fakeEmb puts texts holding "race" close to "Formula 1".
type fakeEmb struct{}

func (fakeEmb) Name() string { return "fake" }
func (fakeEmb) Embed(_ context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i, t := range texts {
		if strings.Contains(t, "Formula 1") || len(t) > 4 && t[:4] == "Race" {
			out[i] = []float32{1, 0}
		} else {
			out[i] = []float32{0, 1}
		}
	}
	return out, nil
}

func TestBuild(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "sismo.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Now()
	n := 0
	event := func(title, topic string, score float64, countries, places []string, outlets map[string]int) model.Event {
		e := model.Event{Title: title, Topic: topic, FirstSeen: now, LastSeen: now, Score: score, Countries: countries, Places: places, Sources: len(countries) * 2}
		if err := st.SaveEvent(ctx, &e); err != nil {
			t.Fatal(err)
		}
		for c, k := range outlets {
			for range k {
				n++
				a := model.Article{URL: fmt.Sprintf("https://example.org/%d", n), Title: fmt.Sprintf("%s %d", title, n),
					Source: fmt.Sprintf("o%d.example.org", n), Country: c, Published: now, Fetched: now}
				added, err := st.AddArticles(ctx, []model.Article{a})
				if err != nil {
					t.Fatal(err)
				}
				st.Assign(ctx, added[0].ID, e.ID)
			}
		}
		return e
	}
	war := event("War somewhere far", "geopolitics", 50, []string{"DE", "FR", "US"}, nil, map[string]int{"US": 3, "FR": 1})
	strike := event("Rail strike in the country", "politics", 2, []string{"FR"}, []string{"FR"}, map[string]int{"FR": 4})
	belgium := event("Brussels votes a budget", "politics", 1, []string{"BE"}, []string{"BE"}, map[string]int{"BE": 2})
	race := event("Race won in the desert by a rookie", "sport", 1, []string{"US"}, nil, map[string]int{"US": 1})
	chip := event("A new chip for laptops", "tech", 3, []string{"US"}, nil, map[string]int{"US": 1})
	// One local outlet is a local brief, not news of the neighbours.
	event("Police news of a small town", "politics", 9, []string{"BE"}, nil, map[string]int{"BE": 1})
	bike := event("Cycling season opens", "sport", 1, []string{"US"}, nil, map[string]int{"US": 2})

	if err := st.SaveProfile(ctx, store.Profile{Name: "sam", Country: "FR", Neighbors: true, Interests: []string{"Formula 1", "technologie"}}); err != nil {
		t.Fatal(err)
	}
	b, err := Build(ctx, st, fakeEmb{}, Params{Profile: "sam"})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int64{"world": war.ID, "country": strike.ID, "neighbors": belgium.ID, "interest:Formula 1": race.ID, "interest:technologie": chip.ID}
	if len(b.Sections) != len(want) {
		t.Fatalf("sections %+v", b.Sections)
	}
	seen := map[int64]string{}
	for _, s := range b.Sections {
		if len(s.Events) == 0 || s.Events[0].ID != want[s.Key] {
			t.Errorf("%s: %+v", s.Key, s.Events)
		}
		for _, e := range s.Events {
			if k, ok := seen[e.ID]; ok {
				t.Errorf("event %d in %s and %s", e.ID, k, s.Key)
			}
			seen[e.ID] = s.Key
		}
	}
	if b.Sections[1].Events[0].LocalSources != 4 || b.Sections[1].Events[0].Why == "" {
		t.Errorf("country item %+v", b.Sections[1].Events[0])
	}
	// Explicit params win over the profile's.
	b, err = Build(ctx, st, nil, Params{Profile: "sam", Country: "BE", Interests: []string{"desert"}})
	if err != nil {
		t.Fatal(err)
	}
	if b.Country != "BE" || b.Sections[len(b.Sections)-1].Key != "interest:desert" || b.Sections[len(b.Sections)-1].Events[0].ID != race.ID {
		t.Fatalf("override: %+v", b)
	}
	// Aliases match the articles' titles, in any of their languages.
	b, err = Build(ctx, st, nil, Params{Interests: []string{"vélo|cycling season|bicycle", "nothing|nada"}})
	if err != nil {
		t.Fatal(err)
	}
	last := b.Sections[len(b.Sections)-2]
	if last.Key != "interest:vélo" || last.Title != "vélo" || len(last.Events) != 1 || last.Events[0].ID != bike.ID || !strings.Contains(last.Events[0].Why, "2 articles") {
		t.Fatalf("aliases: %+v", last)
	}
	if got := b.Sections[len(b.Sections)-1]; got.Key != "interest:nothing" || len(got.Events) != 0 {
		t.Fatalf("no match: %+v", got)
	}
	if _, err := Build(ctx, st, nil, Params{Profile: "nobody"}); err == nil {
		t.Fatal("unknown profile: no error")
	}
}

func TestWorldFillAndShortAliases(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "sismo.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Now()
	n := 0
	event := func(title string, score float64) model.Event {
		e := model.Event{Title: title, Topic: "other", FirstSeen: now, LastSeen: now, Score: score, Countries: []string{"US"}, Sources: 1}
		if err := st.SaveEvent(ctx, &e); err != nil {
			t.Fatal(err)
		}
		n++
		a := model.Article{URL: fmt.Sprintf("https://example.org/%d", n), Title: title, Source: "o.example.org", Country: "US", Published: now, Fetched: now}
		added, err := st.AddArticles(ctx, []model.Article{a})
		if err != nil {
			t.Fatal(err)
		}
		st.Assign(ctx, added[0].ID, e.ID)
		return e
	}
	ai := event("New AI model released", 3)
	italian := event("Vicino ai confini della città", 2) // Italian "ai": not AI
	event("Quiet day at the market", 1)

	// No event is widely covered (one outlet each): the world section still
	// holds the best scored ones.
	b, err := Build(ctx, st, nil, Params{Per: 2})
	if err != nil {
		t.Fatal(err)
	}
	if w := b.Sections[0]; w.Key != "world" || len(w.Events) != 2 || w.Events[0].ID != ai.ID || w.Events[1].ID != italian.ID {
		t.Fatalf("world fill: %+v", w)
	}

	// A short alias matches only as written, a whole word of a title.
	b, err = Build(ctx, st, nil, Params{Per: 1, Interests: []string{"AI|IA"}})
	if err != nil {
		t.Fatal(err)
	}
	got := b.Sections[1]
	for _, e := range got.Events {
		if e.ID == italian.ID {
			t.Fatalf("AI matched the Italian ai: %+v", got)
		}
	}
	if len(got.Events) != 1 || got.Events[0].ID != ai.ID {
		t.Fatalf("short alias: %+v", got)
	}
}
