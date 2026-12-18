package mcpserver

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/model"
)

// Syndicated copies of one headline in one country show once, with their count.
func TestCopiesShowOnce(t *testing.T) {
	st := world()
	for i := range 5 {
		st.articles = append(st.articles, model.Article{ID: int64(100 + i), EventID: 1, Source: fmt.Sprintf("paper%d.example.org", i), Country: "GB",
			Lang: "en", Title: "Leaders meet in Geneva — live", URL: fmt.Sprintf("https://paper%d.example.org/x", i), Published: now.Add(-time.Hour)})
	}
	st.articles = append(st.articles, model.Article{ID: 200, EventID: 1, Source: "bbc.example.org", Country: "GB", Lang: "en",
		Title: "Geneva talks open", URL: "https://bbc.example.org/x", Published: now.Add(-time.Hour)})
	_, c := connect(t, st, nil)

	var ev eventDetailOut
	if e := c.call("world_event", map[string]any{"id": 1}, &ev); e != "" {
		t.Fatal(e)
	}
	i := slices.IndexFunc(ev.Countries, func(g countryGroup[articleOut]) bool { return g.Country == "GB" })
	if i < 0 {
		t.Fatalf("no GB in %+v", ev.Countries)
	}
	gb := ev.Countries[i]
	if gb.Articles != 6 || gb.Outlets != 6 || len(gb.Items) != 2 || gb.Items[0].Copies != 5 || gb.Items[1].Copies != 0 {
		t.Fatalf("GB %+v", gb)
	}

	var cmp compareOut
	if e := c.call("world_compare", map[string]any{"id": 1}, &cmp); e != "" {
		t.Fatal(e)
	}
	for _, g := range cmp.Countries {
		if g.Country == "GB" && (len(g.Items) != 2 || g.Items[0].Copies != 5) {
			t.Fatalf("compare GB %+v", g)
		}
		for _, it := range g.Items {
			if it.Published == "" {
				t.Fatalf("no published in %+v", it)
			}
		}
	}
}

// searchStore is a store whose full-text search matches loosely, as FTS does.
type searchStore struct{ *fakeStore }

func (s searchStore) Search(_ context.Context, _ string, _ time.Time, limit int) ([]model.Article, error) {
	out := slices.Clone(s.articles)
	slices.SortStableFunc(out, func(a, b model.Article) int { return b.Published.Compare(a.Published) })
	return out[:min(len(out), limit)], nil
}

func TestSearchWholeWordsAndRanking(t *testing.T) {
	st := world()
	st.articles = nil
	add := func(id, ev int64, title string, h int) {
		st.articles = append(st.articles, model.Article{ID: id, EventID: ev, Source: "s.example.org", Title: title,
			URL: fmt.Sprintf("https://s.example.org/%d", id), Published: now.Add(-time.Duration(h) * time.Hour)})
	}
	add(1, 2, "AI chips in short supply", 3)      // event 2: 2 sources
	add(2, 3, "Le Pen ai detto", 0)               // Italian "ai"
	add(3, 4, "Small AI startup raises money", 1) // event 4: 1 source
	add(4, 1, "La Francophonie se réunit", 0)     // not France
	add(5, 4, "France: l'IA à l'école", 2)        // France, 1 source
	add(6, 2, "La grève continue en FRANCE", 4)   // France in capitals, case-free word
	st.events = append(st.events, model.Event{ID: 4, Title: "Startup", Sources: 1, LastSeen: now})
	_, c := connect(t, searchStore{st}, nil)

	ids := func(args map[string]any) []int64 {
		var out searchOut
		if e := c.call("world_search", args, &out); e != "" {
			t.Fatal(e)
		}
		var got []int64
		for _, a := range out.Articles {
			got = append(got, a.ID)
		}
		return got
	}
	// Multi-source stories first, then the newest.
	if got := ids(map[string]any{"query": "AI"}); !slices.Equal(got, []int64{1, 3}) {
		t.Fatalf("AI: %v", got)
	}
	if got := ids(map[string]any{"query": "france"}); !slices.Equal(got, []int64{6, 5}) {
		t.Fatalf("france: %v", got)
	}
	if got := ids(map[string]any{"query": "AI", "min_sources": 2}); !slices.Equal(got, []int64{1}) {
		t.Fatalf("min_sources: %v", got)
	}
	if got := ids(map[string]any{"query": "greve"}); !slices.Equal(got, []int64{6}) {
		t.Fatalf("accents: %v", got)
	}
}

type countingStore struct{ *fakeStore }

func (countingStore) CountEvents(context.Context, time.Time) (int, error) { return 1234, nil }

func TestStatusTrueCount(t *testing.T) {
	_, c := connect(t, countingStore{world()}, nil)
	var out statusOut
	if e := c.call("world_status", nil, &out); e != "" || out.Today != 1234 {
		t.Fatalf("status %s %+v", e, out)
	}
}

func TestGrowth(t *testing.T) {
	a := func(src string, h float64) model.Article {
		return model.Article{Source: src, Published: now.Add(-time.Duration(h * float64(time.Hour)))}
	}
	for _, c := range []struct {
		arts []model.Article
		want float64
	}{
		{nil, 0},
		{[]model.Article{a("x", 3), a("y", 5)}, 0},                                    // nothing in 2h
		{[]model.Article{a("x", 1), a("y", 3), a("z", 4), a("w", 7)}, 1},              // 1 in 2h, 3 in the 6h before: steady
		{[]model.Article{a("x", 1), a("y", 1.5), a("x", 1.2), a("z", 5)}, 6},          // 2 vs 1: 3 times the pace
		{[]model.Article{a("x", 0.5), a("y", 1), a("z", 1.5), a("w", 20)}, 9},         // 3 vs none (base 1)
		{[]model.Article{a("x", 0.5), a("x", 3), a("x", 4), a("x", 5), a("x", 6)}, 3}, // one outlet both sides
	} {
		if got := growth(c.arts, now); got != c.want {
			t.Errorf("growth(%d articles) = %v, want %v", len(c.arts), got, c.want)
		}
	}
}

func TestMatcher(t *testing.T) {
	for _, c := range []struct {
		query, text string
		want        bool
	}{
		{"AI", "OpenAI ships AI-powered tools", true},
		{"AI", "Detto ai giornalisti", false},
		{"AI", "OpenAI ships", false},
		{"France", "La Francophonie", false},
		{"France", "En FRANCE, la grève", true},
		{"grève", "La greve", true},
		{"EU tariffs", "EU sets new tariffs", true},
		{"EU tariffs", "EU sets new duties", false},
	} {
		if got := newMatcher(c.query).match(c.text); got != c.want {
			t.Errorf("%q in %q = %v", c.query, c.text, got)
		}
	}
}
