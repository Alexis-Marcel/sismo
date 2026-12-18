package live

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParse(t *testing.T) {
	for _, tc := range []struct {
		file       string
		live, embd bool
		video      string
		title      string
		err        bool
	}{
		{file: "live.html", live: true, embd: true, video: "HvZt-nh9sGg", title: "FRANCE 24 English – LIVE – International Breaking News & Top stories - 24/7 stream"},
		{file: "upcoming.html"},
		{file: "channel.html"},
		{file: "noembed.html", live: true, video: "p-Yq-LfaFRU", title: "Live: news & more"},
		{file: "consent.html", err: true},
	} {
		st, err := parse(fixture(t, tc.file))
		if (err != nil) != tc.err {
			t.Fatalf("%s: error %v", tc.file, err)
		}
		if st.Live != tc.live || st.Embeddable != tc.embd || st.VideoID != tc.video || st.Title != tc.title {
			t.Errorf("%s: %+v", tc.file, st)
		}
	}
}

func TestTable(t *testing.T) {
	keys := map[string]bool{}
	ids := map[string]bool{}
	for _, c := range Channels {
		if keys[c.Key] || ids[c.YouTube] {
			t.Errorf("%s: duplicate", c.Key)
		}
		keys[c.Key], ids[c.YouTube] = true, true
		if len(c.YouTube) != 24 || !strings.HasPrefix(c.YouTube, "UC") || !strings.HasPrefix(c.Handle, "@") ||
			len(c.Country) != 2 || len(c.Lang) != 2 || c.Name == "" {
			t.Errorf("%+v: incomplete", c)
		}
	}
	c := Channels[0]
	if c.WatchURL() != "https://www.youtube.com/@France24_en/live" ||
		c.EmbedURL() != "https://www.youtube.com/embed/live_stream?channel=UCQfwfsi5VrQ8yKZ-UWmAEFg" {
		t.Fatal(c.WatchURL(), c.EmbedURL())
	}
}

// fakeYouTube serves each channel id's /live page from a fixture.
func fakeYouTube(t *testing.T, pages map[string]string) (*httptest.Server, *atomic.Int32) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if !strings.Contains(r.Header.Get("Cookie"), "SOCS=") || !strings.Contains(r.UserAgent(), "Mozilla") {
			w.Write(fixture(t, "consent.html"))
			return
		}
		id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/channel/"), "/live")
		page, ok := pages[id]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Write(fixture(t, page))
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

func TestChecker(t *testing.T) {
	chs := []Channel{
		{Key: "a", YouTube: "UCa"}, {Key: "b", YouTube: "UCb"}, {Key: "c", YouTube: "UCc"}, {Key: "d", YouTube: "UCd"},
	}
	srv, hits := fakeYouTube(t, map[string]string{"UCa": "live.html", "UCb": "channel.html", "UCc": "upcoming.html"})
	clock := time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	now := func() time.Time { mu.Lock(); defer mu.Unlock(); return clock }
	c := NewChecker(Options{Base: srv.URL, Now: now, Concurrency: 2})

	c.Check(context.Background(), chs)
	if st := c.Status("a"); !st.Live || st.VideoID != "HvZt-nh9sGg" || !st.Embeddable || !st.Checked.Equal(clock) {
		t.Fatalf("a: %+v", st)
	}
	if st := c.Status("b"); st.Live || st.Err != "" || st.Checked.IsZero() {
		t.Fatalf("b: %+v", st)
	}
	if st := c.Status("c"); st.Live {
		t.Fatalf("c (upcoming): %+v", st)
	}
	if st := c.Status("d"); st.Err == "" || st.Live {
		t.Fatalf("d (404): %+v", st)
	}
	if hits.Load() != 4 {
		t.Fatalf("hits %d", hits.Load())
	}

	// Fresh statuses are not checked again; stale ones are.
	c.Check(context.Background(), chs)
	if hits.Load() != 4 {
		t.Fatalf("checked again within the TTL: %d", hits.Load())
	}
	mu.Lock()
	clock = clock.Add(31 * time.Minute)
	mu.Unlock()
	c.Check(context.Background(), chs[:1])
	if hits.Load() != 5 || !c.Status("a").Checked.Equal(now()) {
		t.Fatalf("stale not checked: %d", hits.Load())
	}
}

func TestCheckerCancelled(t *testing.T) {
	block := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-block:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(func() { close(block); srv.Close() })
	c := NewChecker(Options{Base: srv.URL})
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	c.Check(ctx, []Channel{{Key: "a", YouTube: "UCa"}})
	if st := c.Status("a"); !st.Checked.IsZero() {
		t.Fatalf("a cancelled check was stored: %+v", st)
	}
}

func keys(ps []Pick) []string {
	var out []string
	for _, p := range ps {
		out = append(out, p.Key)
	}
	return out
}

func TestRank(t *testing.T) {
	none := func(string) Status { return Status{} }

	// A story about Ukraine, told by French and German outlets.
	ps := Rank(Channels, Query{Places: []string{"UA", "RU"}, Countries: []string{"FR", "DE"}, Langs: []string{"fr", "de"}}, none)
	if ps[0].Key != "tvpworld" || !strings.Contains(ps[0].Why, "about UA") {
		t.Fatalf("UA: %v (%s)", keys(ps[:5]), ps[0].Why)
	}

	// The asked language wins among channels of the place.
	ps = Rank(Channels, Query{Places: []string{"FR"}, Lang: "fr"}, none)
	if top := keys(ps[:3]); !slices.Contains(top, "france24-fr") || !slices.Contains(top, "franceinfo") {
		t.Fatalf("FR/fr: %v", top)
	}

	// Nothing known: international channels first; NASA only for science.
	ps = Rank(Channels, Query{}, none)
	if !ps[0].International || ps[0].Why != "international" || slices.Contains(keys(ps), "nasa") {
		t.Fatalf("empty: %v", keys(ps[:5]))
	}
	if ps = Rank(Channels, Query{Topic: "science", Places: []string{"US"}}, none); ps[0].Key != "nasa" {
		t.Fatalf("science: %v", keys(ps[:3]))
	}

	// Live first, off air last.
	st := func(k string) Status {
		switch k {
		case "france24-en":
			return Status{Checked: time.Now()} // off air
		case "skynews":
			return Status{Checked: time.Now(), Live: true}
		}
		return Status{}
	}
	ps = Rank(Channels, Query{Places: []string{"GB"}}, st)
	if ps[0].Key != "skynews" || ps[len(ps)-1].Key != "france24-en" {
		t.Fatalf("live: %v ... %s", keys(ps[:3]), ps[len(ps)-1].Key)
	}
}

func TestCleanTitle(t *testing.T) {
	if got := cleanTitle("LIVE\n\x00 news"); got != "LIVE news" {
		t.Errorf("cleanTitle = %q", got)
	}
	if got := []rune(cleanTitle(strings.Repeat("é", 1000))); len(got) != titleLen+1 {
		t.Errorf("kept %d runes", len(got))
	}
}
