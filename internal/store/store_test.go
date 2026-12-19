package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/model"
)

var ctx = context.Background()

func open(t *testing.T) (*Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "sismo.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, path
}

func art(n int, src, title string, at time.Time) model.Article {
	return model.Article{
		URL: fmt.Sprintf("https://%s/a/%d", src, n), Title: title, Summary: "summary " + title,
		Source: src, Country: "FR", Lang: "fr", Origin: "rss",
		Topics: []string{"tech"}, Places: []string{"US"}, Published: at, Fetched: at,
	}
}

func TestArticleRoundTrip(t *testing.T) {
	s, _ := open(t)
	now := time.Date(2026, 12, 18, 8, 0, 0, 123456789, time.FixedZone("x", 3600))
	added, err := s.AddArticles(ctx, []model.Article{art(1, "example.org", "Hello world", now)})
	if err != nil || len(added) != 1 || added[0].ID == 0 {
		t.Fatalf("add: %v %+v", err, added)
	}
	ev := model.Event{Title: "Hello", Topic: "tech", FirstSeen: now, LastSeen: now, Articles: 1, Sources: 1,
		Countries: []string{"FR"}, Langs: []string{"fr"}, Places: []string{"US"}, Score: 3.5, Velocity: 1, Rising: true,
		Centroid: []float32{0.5, -0.25, 1}}
	if err := s.SaveEvent(ctx, &ev); err != nil || ev.ID == 0 {
		t.Fatalf("save: %v %d", err, ev.ID)
	}
	if err := s.Assign(ctx, added[0].ID, ev.ID); err != nil {
		t.Fatal(err)
	}
	got, arts, err := s.Event(ctx, ev.ID)
	if err != nil {
		t.Fatal(err)
	}
	ev.FirstSeen, ev.LastSeen = now.UTC().Truncate(time.Millisecond), now.UTC().Truncate(time.Millisecond)
	if !reflect.DeepEqual(got, ev) {
		t.Errorf("event:\n got %+v\nwant %+v", got, ev)
	}
	want := added[0]
	want.EventID = ev.ID
	if len(arts) != 1 || !reflect.DeepEqual(arts[0], want) {
		t.Errorf("articles:\n got %+v\nwant %+v", arts, want)
	}

	ev.Score, ev.Title = 9, "Updated"
	if err := s.SaveEvent(ctx, &ev); err != nil {
		t.Fatal(err)
	}
	if got, _, _ := s.Event(ctx, ev.ID); got.Score != 9 || got.Title != "Updated" {
		t.Errorf("update lost: %+v", got)
	}
	if _, _, err := s.Event(ctx, 999); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing event: %v", err)
	}
	if err := s.Assign(ctx, 999, ev.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing article: %v", err)
	}
}

func TestDedupe(t *testing.T) {
	s, _ := open(t)
	now := time.Now()
	first, err := s.AddArticles(ctx, []model.Article{art(1, "a.example", "Big News: Rocket   Lands!", now)})
	if err != nil || len(first) != 1 {
		t.Fatal(err, first)
	}
	batch := []model.Article{
		art(1, "a.example", "Other title", now),              // same URL
		art(2, "a.example", "big news rocket lands", now),    // same source, same normalised title
		art(3, "b.example", "Big News: Rocket Lands!", now),  // other source: new
		art(4, "c.example", "Twin", now),                     // new
		art(5, "c.example", "twin.", now),                    // duplicate inside the batch (title)
		art(4, "c.example", "Different", now),                // duplicate inside the batch (URL)
		{URL: "https://d.example/x", Source: "d.example"},    // no title: dedupe by URL only
		{URL: "https://d.example/y", Source: "d.example"},    // no title, other URL: new
		{Title: "no url", Source: "d.example", Fetched: now}, // no URL: dropped
		art(6, "c.example", "Twin — part two", now),          // new
		art(7, "c.example", "Twin - part two", now),          // dash variants are the same
	}
	added, err := s.AddArticles(ctx, batch)
	if err != nil {
		t.Fatal(err)
	}
	var urls []string
	for _, a := range added {
		if a.ID == 0 {
			t.Errorf("no ID: %+v", a)
		}
		urls = append(urls, a.URL)
	}
	want := []string{"https://b.example/a/3", "https://c.example/a/4", "https://d.example/x", "https://d.example/y", "https://c.example/a/6"}
	if !reflect.DeepEqual(urls, want) {
		t.Errorf("added %v, want %v", urls, want)
	}
}

func TestNormTitle(t *testing.T) {
	for in, want := range map[string]string{
		"  Big News: Rocket   Lands! ": "big news rocket lands",
		"L'Élysée répond":              "lélysée répond",
		"U.S. — talks":                 "us talks",
		"???":                          "",
	} {
		if got := NormTitle(in); got != want {
			t.Errorf("NormTitle(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestEventsQuery(t *testing.T) {
	s, _ := open(t)
	now := time.Now()
	evs := []model.Event{
		{Title: "a", Topic: "tech", LastSeen: now, Score: 1, Countries: []string{"FR", "US"}, Places: []string{"UA"}},
		{Title: "b", Topic: "politics", LastSeen: now, Score: 5, Countries: []string{"DE"}, Places: []string{"FR"}, Rising: true},
		{Title: "c", Topic: "tech", LastSeen: now.Add(-2 * time.Hour), Score: 3, Countries: []string{"US"}, Places: []string{"US"}, Rising: true},
		{Title: "old", Topic: "tech", LastSeen: now.Add(-48 * time.Hour), Score: 100, Countries: []string{"FR"}},
	}
	for i := range evs {
		evs[i].FirstSeen = evs[i].LastSeen
		if err := s.SaveEvent(ctx, &evs[i]); err != nil {
			t.Fatal(err)
		}
	}
	titles := func(q model.EventQuery) []string {
		t.Helper()
		got, err := s.Events(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, e := range got {
			if e.Centroid != nil {
				t.Errorf("Events returns centroids")
			}
			out = append(out, e.Title)
		}
		return out
	}
	for name, c := range map[string]struct {
		q    model.EventQuery
		want []string
	}{
		"default 24h":  {model.EventQuery{}, []string{"b", "c", "a"}},
		"since":        {model.EventQuery{Since: now.Add(-72 * time.Hour)}, []string{"old", "b", "c", "a"}},
		"topic":        {model.EventQuery{Topic: "tech"}, []string{"c", "a"}},
		"country":      {model.EventQuery{Country: "us"}, []string{"c", "a"}},
		"place":        {model.EventQuery{Place: "FR"}, []string{"b"}},
		"rising":       {model.EventQuery{Rising: true}, []string{"b", "c"}},
		"limit":        {model.EventQuery{Limit: 1}, []string{"b"}},
		"combined":     {model.EventQuery{Topic: "tech", Country: "FR", Place: "UA"}, []string{"a"}},
		"none":         {model.EventQuery{Country: "JP"}, nil},
		"recent first": {model.EventQuery{Since: now.Add(-time.Hour)}, []string{"b", "a"}},
	} {
		if got := titles(c.q); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %v, want %v", name, got, c.want)
		}
	}

	act, err := s.ActiveEvents(ctx, now.Add(-3*time.Hour))
	if err != nil || len(act) != 3 {
		t.Fatalf("active: %v %d", err, len(act))
	}
}

func TestActiveEventsCentroid(t *testing.T) {
	s, _ := open(t)
	e := model.Event{Title: "x", LastSeen: time.Now(), Centroid: []float32{1, 2, 3}}
	if err := s.SaveEvent(ctx, &e); err != nil {
		t.Fatal(err)
	}
	act, err := s.ActiveEvents(ctx, time.Now().Add(-time.Minute))
	if err != nil || len(act) != 1 || !reflect.DeepEqual(act[0].Centroid, e.Centroid) {
		t.Fatalf("got %v %+v", err, act)
	}
}

func TestSearch(t *testing.T) {
	s, _ := open(t)
	now := time.Now()
	a := art(1, "x.example", "Élections en France: le résultat", now.Add(-3*time.Hour))
	b := art(2, "x.example", "France wins the match", now.Add(-time.Hour))
	c := art(3, "x.example", "Quiet day", now.Add(-time.Minute))
	c.Summary = "Nothing in france today"
	old := art(4, "x.example", "France old news", now.Add(-72*time.Hour))
	if _, err := s.AddArticles(ctx, []model.Article{a, b, c, old}); err != nil {
		t.Fatal(err)
	}
	search := func(words string, since time.Time) []string {
		t.Helper()
		got, err := s.Search(ctx, words, since, 10)
		if err != nil {
			t.Fatalf("search %q: %v", words, err)
		}
		var out []string
		for _, a := range got {
			out = append(out, a.Title)
		}
		return out
	}
	day := now.Add(-24 * time.Hour)
	if got, want := search("france", day), []string{c.Title, b.Title, a.Title}; !reflect.DeepEqual(got, want) {
		t.Errorf("france: %v", got)
	}
	if got := search("France match", day); !reflect.DeepEqual(got, []string{b.Title}) {
		t.Errorf("all words: %v", got)
	}
	if got := search("elections", day); !reflect.DeepEqual(got, []string{a.Title}) {
		t.Errorf("diacritics: %v", got)
	}
	if got := search("france", time.Time{}); len(got) != 4 {
		t.Errorf("since zero: %v", got)
	}
	if got := search(`"OR AND NEAR( *`, day); got != nil {
		t.Errorf("syntax-like input: %v", got)
	}
	if got := search("", day); got != nil {
		t.Errorf("empty: %v", got)
	}
}

func TestPrune(t *testing.T) {
	s, _ := open(t)
	now := time.Now()
	cut := now.Add(-24 * time.Hour)
	old := now.Add(-48 * time.Hour)
	added, err := s.AddArticles(ctx, []model.Article{
		art(1, "x.example", "old loose", old),
		art(2, "x.example", "old in old event", old),
		art(3, "x.example", "old in live event", old),
		art(4, "x.example", "new loose", now),
	})
	if err != nil {
		t.Fatal(err)
	}
	dead := model.Event{Title: "dead", LastSeen: old}
	live := model.Event{Title: "live", LastSeen: now}
	for _, e := range []*model.Event{&dead, &live} {
		if err := s.SaveEvent(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	s.Assign(ctx, added[1].ID, dead.ID)
	s.Assign(ctx, added[2].ID, live.ID)
	if err := s.Prune(ctx, cut); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Event(ctx, dead.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("dead event kept: %v", err)
	}
	_, arts, err := s.Event(ctx, live.ID)
	if err != nil || len(arts) != 1 {
		t.Errorf("live event lost its article: %v %v", err, arts)
	}
	got, _ := s.Search(ctx, "old", time.Time{}, 10)
	if len(got) != 1 || got[0].Title != "old in live event" {
		t.Errorf("pruned search: %+v", got)
	}
	if got, _ := s.Search(ctx, "new", time.Time{}, 10); len(got) != 1 {
		t.Errorf("new article pruned: %+v", got)
	}
}

func TestConcurrentWriters(t *testing.T) {
	s, _ := open(t)
	now := time.Now()
	var wg sync.WaitGroup
	errs := make(chan error, 64)
	for w := 0; w < 8; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				// half the URLs are shared between writers
				n := i
				if i%2 == 0 {
					n = w*1000 + i
				}
				added, err := s.AddArticles(ctx, []model.Article{art(n, "x.example", fmt.Sprintf("title %d", n), now)})
				if err != nil {
					errs <- err
					return
				}
				e := model.Event{Title: "e", LastSeen: now, Centroid: []float32{float32(w)}}
				if err := s.SaveEvent(ctx, &e); err != nil {
					errs <- err
					return
				}
				for _, a := range added {
					if err := s.Assign(ctx, a.ID, e.ID); err != nil {
						errs <- err
						return
					}
				}
				if _, err := s.Events(ctx, model.EventQuery{}); err != nil {
					errs <- err
					return
				}
			}
		}(w)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	got, err := s.Search(ctx, "title", time.Time{}, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if want := 8*10 + 10; len(got) != want {
		t.Errorf("%d articles, want %d", len(got), want)
	}
}

func TestReopen(t *testing.T) {
	s, path := open(t)
	if _, err := s.AddArticles(ctx, []model.Article{art(1, "x.example", "kept", time.Now())}); err != nil {
		t.Fatal(err)
	}
	e := model.Event{Title: "kept", LastSeen: time.Now()}
	s.SaveEvent(ctx, &e)
	s.Close()
	s2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	if got, _ := s2.Search(ctx, "kept", time.Time{}, 10); len(got) != 1 {
		t.Errorf("article lost: %v", got)
	}
	if _, _, err := s2.Event(ctx, e.ID); err != nil {
		t.Errorf("event lost: %v", err)
	}
	if added, _ := s2.AddArticles(ctx, []model.Article{art(1, "x.example", "kept", time.Now())}); len(added) != 0 {
		t.Errorf("dedupe lost after reopen: %v", added)
	}
}

func TestBigBatch(t *testing.T) {
	s, _ := open(t)
	now := time.Now()
	batch := make([]model.Article, 5000)
	for i := range batch {
		batch[i] = art(i, fmt.Sprintf("s%d.example", i%50), fmt.Sprintf("Story number %d about things", i), now)
	}
	start := time.Now()
	added, err := s.AddArticles(ctx, batch)
	took := time.Since(start)
	if err != nil || len(added) != 5000 {
		t.Fatalf("%v %d", err, len(added))
	}
	t.Logf("5000 articles in %v", took)
	start = time.Now()
	added, err = s.AddArticles(ctx, batch)
	if err != nil || len(added) != 0 {
		t.Fatalf("%v %d", err, len(added))
	}
	t.Logf("5000 duplicates in %v", time.Since(start))
	if took > 30*time.Second {
		t.Errorf("too slow: %v", took)
	}
}

func TestCountEventsAndEventsByID(t *testing.T) {
	s, _ := open(t)
	now := time.Now()
	var ids []int64
	for i, seen := range []time.Time{now, now.Add(-time.Hour), now.Add(-48 * time.Hour)} {
		e := model.Event{Title: fmt.Sprintf("event %d", i), Topic: "tech", FirstSeen: seen, LastSeen: seen, Sources: i + 1}
		if err := s.SaveEvent(ctx, &e); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, e.ID)
	}
	n, err := s.CountEvents(ctx, now.Add(-24*time.Hour))
	if err != nil || n != 2 {
		t.Fatalf("count = %d, %v; want 2", n, err)
	}
	evs, err := s.EventsByID(ctx, []int64{ids[0], ids[2], 9999})
	if err != nil {
		t.Fatal(err)
	}
	got := map[int64]int{}
	for _, e := range evs {
		got[e.ID] = e.Sources
		if e.Centroid != nil {
			t.Error("centroid returned")
		}
	}
	if len(got) != 2 || got[ids[0]] != 1 || got[ids[2]] != 3 {
		t.Fatalf("events by id = %v", got)
	}
	if evs, err := s.EventsByID(ctx, nil); err != nil || evs != nil {
		t.Fatalf("no ids: %v, %v", evs, err)
	}
	// An event merged into another (emptied at the epoch) is gone.
	merged := model.Event{Title: "merged", FirstSeen: time.Unix(0, 0), LastSeen: time.Unix(0, 0)}
	if err := s.SaveEvent(ctx, &merged); err != nil {
		t.Fatal(err)
	}
	if evs, err := s.EventsByID(ctx, []int64{merged.ID}); err != nil || len(evs) != 0 {
		t.Fatalf("merged event listed: %+v, %v", evs, err)
	}
}

// Activity counts the articles by step, the events and the outlet countries.
func TestActivity(t *testing.T) {
	s, _ := open(t)
	now := time.Date(2026, 3, 1, 12, 7, 0, 0, time.UTC)
	step := 15 * time.Minute
	since := now.Truncate(step).Add(-time.Hour)
	var arts []model.Article
	for i, d := range []time.Duration{-time.Minute, 0, time.Minute, 16 * time.Minute, 50 * time.Minute, 2 * time.Hour} {
		a := art(i, "example.org", fmt.Sprintf("title %d", i), since.Add(d))
		a.Country = []string{"FR", "DE"}[i%2]
		arts = append(arts, a)
	}
	if _, err := s.AddArticles(ctx, arts); err != nil {
		t.Fatal(err)
	}
	ev := model.Event{Title: "e", LastSeen: now, Rising: true}
	if err := s.SaveEvent(ctx, &ev); err != nil {
		t.Fatal(err)
	}
	p, err := s.Activity(ctx, since, step, 4)
	if err != nil {
		t.Fatal(err)
	}
	if p.Events != 1 || p.Rising != 1 || p.Countries != 2 {
		t.Fatalf("%+v", p)
	}
	if got := p.Counts; len(got) != 4 || got[0] != 2 || got[1] != 1 || got[2] != 0 || got[3] != 1 {
		t.Fatal(got)
	}
	if _, err := s.Activity(ctx, since, 0, 4); err == nil {
		t.Fatal("zero step accepted")
	}
}

func TestCompactAfterPrune(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "s.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	old := time.Now().Add(-72 * time.Hour)
	var arts []model.Article
	for i := range 2000 {
		arts = append(arts, model.Article{URL: fmt.Sprintf("https://example.org/%d", i),
			Title:  fmt.Sprintf("headline number %d %s", i, strings.Repeat("words ", 40)),
			Source: "example.org", Published: old, Fetched: old})
	}
	if _, err := s.AddArticles(ctx, arts); err != nil {
		t.Fatal(err)
	}
	if vac, err := s.Compact(ctx); err != nil || vac { // checkpoint only: nothing is free yet
		t.Fatalf("first Compact = %v, %v; want a checkpoint only", vac, err)
	}
	before, _ := os.Stat(path)
	if err := s.Prune(ctx, time.Now().Add(-24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	after, _ := os.Stat(path)
	if after.Size() >= before.Size() {
		t.Fatalf("file did not shrink: %d -> %d bytes", before.Size(), after.Size())
	}
	if wal, err := os.Stat(path + "-wal"); err == nil && wal.Size() != 0 {
		t.Fatalf("WAL not truncated: %d bytes", wal.Size())
	}
	if again, err := s.Compact(ctx); err != nil || again {
		t.Fatalf("second Compact = %v, %v; want no rewrite", again, err)
	}
}

// Old lone events stay out of a reload; covered ones stay in.
func TestActiveEventsSkipsOldLoneOnes(t *testing.T) {
	s, _ := open(t)
	now := time.Now()
	for _, e := range []model.Event{
		{Title: "lone old", LastSeen: now.Add(-10 * time.Hour), Sources: 1},
		{Title: "covered old", LastSeen: now.Add(-10 * time.Hour), Sources: 3},
		{Title: "lone new", LastSeen: now, Sources: 1},
	} {
		if err := s.SaveEvent(ctx, &e); err != nil {
			t.Fatal(err)
		}
	}
	act, err := s.ActiveEvents(ctx, now.Add(-48*time.Hour))
	if err != nil || len(act) != 2 || act[0].Title != "covered old" || act[1].Title != "lone new" {
		t.Fatalf("got %v %+v", err, act)
	}
}

func TestCoveredEvents(t *testing.T) {
	s, _ := open(t)
	now := time.Now()
	for _, e := range []model.Event{{Title: "a", LastSeen: now, Sources: 1}, {Title: "b", LastSeen: now, Sources: 4}} {
		if err := s.SaveEvent(ctx, &e); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.CoveredEvents(ctx, now.Add(-time.Hour), 3)
	if err != nil || len(got) != 1 || got[0].Title != "b" {
		t.Fatalf("%v %+v", err, got)
	}
}
