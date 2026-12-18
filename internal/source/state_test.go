package source

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// A restarted source picks up its predecessor's state: RSS answers 304, HN
// does not read the stories again, GDELT goes on from its last slot.
func TestStateRoundTrip(t *testing.T) {
	s := &feedServer{hits: map[string]int{}, t: t}
	srv := httptest.NewServer(s)
	defer srv.Close()
	feeds := []Feed{{URL: srv.URL + "/nyt-world.xml", Name: "NYT", Lang: "en"}}
	old := NewRSS(feeds, clock())
	if arts, err := old.Fetch(context.Background()); err != nil || len(arts) == 0 {
		t.Fatalf("first fetch: %d, %v", len(arts), err)
	}
	restarted := NewRSS(feeds, clock())
	if err := restarted.Restore(old.State()); err != nil {
		t.Fatal(err)
	}
	if arts, err := restarted.Fetch(context.Background()); err != nil || len(arts) != 0 {
		t.Fatalf("after restore: %d articles, %v", len(arts), err)
	}

	hn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, "testdata/hn"+strings.TrimPrefix(r.URL.Path, "/item"))
	}))
	defer hn.Close()
	h1 := NewHN(WithBaseURL(hn.URL), clock())
	if arts, _ := h1.Fetch(context.Background()); len(arts) == 0 {
		t.Fatal("hn: nothing")
	}
	h2 := NewHN(WithBaseURL(hn.URL), clock())
	if err := h2.Restore(h1.State()); err != nil {
		t.Fatal(err)
	}
	if arts, _ := h2.Fetch(context.Background()); len(arts) != 0 {
		t.Fatalf("hn after restore: %d articles", len(arts))
	}

	// GDELT: a recent slot is kept, an old one is brought to gdeltGiveUp ago.
	g := NewGDELT(clock())
	recent := fixedNow.Add(-30 * time.Minute)
	if err := g.Restore([]byte(`{"lastupdate.txt":"` + recent.Format(time.RFC3339) +
		`","lastupdate-translation.txt":"2026-12-01T00:00:00Z"}`)); err != nil {
		t.Fatal(err)
	}
	if !g.feeds[0].last.Equal(recent) || !g.feeds[1].last.Equal(fixedNow.Add(-gdeltGiveUp)) {
		t.Fatalf("gdelt slots %s %s", g.feeds[0].last, g.feeds[1].last)
	}
	if st := string(g.State()); !strings.Contains(st, recent.Format(time.RFC3339)) {
		t.Fatalf("gdelt state %s", st)
	}
	if err := g.Restore([]byte("nope")); err == nil {
		t.Fatal("no error on a broken state")
	}
}
