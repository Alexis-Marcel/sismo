package source

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestWikiFetch(t *testing.T) {
	day, err := os.ReadFile("testdata/wiki/day.json")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var pages, agents []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		pages = append(pages, r.URL.Query().Get("page"))
		agents = append(agents, r.UserAgent())
		mu.Unlock()
		if r.URL.Query().Get("page") == "Portal:Current_events/2026_December_18" {
			w.Write(day)
			return
		}
		w.Write([]byte(`{"error":{"code":"missingtitle","info":"The page you specified doesn't exist."}}`))
	}))
	defer srv.Close()

	now := time.Date(2026, 12, 18, 9, 30, 0, 0, time.UTC)
	w := NewWiki(WithBaseURL(srv.URL), WithVersion("0.1"), withClock(func() time.Time { return now }))
	if w.Name() != "wiki" || w.Interval() != 30*time.Minute {
		t.Fatalf("name %q interval %v", w.Name(), w.Interval())
	}
	arts, err := w.Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 2 || pages[0] != "Portal:Current_events/2026_December_18" || pages[1] != "Portal:Current_events/2026_December_17" {
		t.Errorf("pages %v", pages)
	}
	if !strings.HasPrefix(agents[0], "sismo/0.1 (") {
		t.Errorf("user agent %q", agents[0])
	}
	if len(arts) != 3 {
		t.Fatalf("got %d articles, want 3: %+v", len(arts), arts)
	}
	a := arts[0]
	if a.Title != "Country A attacks at least eight tankers in the strait & the gulf." {
		t.Errorf("title %q", a.Title)
	}
	if !strings.HasPrefix(a.URL, "https://www.example.co.uk/news/2026/12/17/tankers") || strings.Contains(a.URL, "utm_") {
		t.Errorf("url %q", a.URL)
	}
	if a.Source != "example.co.uk" || a.Country != "GB" || a.Lang != "en" || a.Origin != "wiki" {
		t.Errorf("article %+v", a)
	}
	if len(a.Topics) != 1 || a.Topics[0] != "geopolitics" {
		t.Errorf("topics %v", a.Topics)
	}
	if !a.Published.Equal(time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC)) || !a.Fetched.Equal(now) {
		t.Errorf("published %v fetched %v", a.Published, a.Fetched)
	}
	if arts[1].Title != "A ferry sinks off the coast, killing 12 people." || len(arts[1].Topics) != 0 || arts[1].Country != "" {
		t.Errorf("disaster item %+v", arts[1])
	}
	if arts[2].Title != "Team B, the champion, wins the final." || arts[2].Topics[0] != "sport" || arts[2].Country != "FR" {
		t.Errorf("sport item %+v", arts[2])
	}
}

func TestWikiFetchError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "down", http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	w := NewWiki(WithBaseURL(srv.URL))
	if _, err := w.Fetch(context.Background()); err == nil {
		t.Fatal("want an error when every page fails")
	}
}

func TestLeafItems(t *testing.T) {
	got := leafItems(`<ul><li>a<ul><li>b</li><li>c</li></ul></li><li class="x">d</li></ul>`)
	if strings.Join(got, ",") != "b,c,d" {
		t.Errorf("leaf items %q", got)
	}
}

func TestWikiSeenAt(t *testing.T) {
	day := time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC)
	now := day.Add(14 * time.Hour)
	if got := seenAt(day, now); !got.Equal(now) {
		t.Fatalf("today: %v", got)
	}
	if got := seenAt(day.AddDate(0, 0, -1), now); !got.Equal(day.Add(-time.Second)) {
		t.Fatalf("yesterday: %v", got)
	}
}
