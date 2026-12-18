package source

import (
	"bytes"
	"compress/gzip"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Alexis-Marcel/sismo/internal/model"
)

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParseFeeds(t *testing.T) {
	cases := []struct {
		file, title, link, summary string
		items                      int
	}{
		// RSS 2.0 with media: elements whose names clash with RSS ones.
		{"nyt-world.xml", "Nightly Clashes in Lebanon Test Whether Hezbollah Still Calls the Shots",
			"https://www.nytimes.com/2026/12/18/world/middleeast/lebanon-hezbollah.html", "Although the militant group", 5},
		// RSS 2.0 on one line.
		{"lemonde.xml", "", "https://www.lemonde.fr/", "", 4},
		// RSS 1.0 (RDF), dates in dc:date.
		{"dw-rdf.xml", "", "https://www.dw.com/", "", 4},
		// Atom, html titles, alternate links.
		{"verge-atom.xml", "", "https://www.theverge.com/ai-artificial-intelligence/1058774/meta-ai-data-center-baaja-permitting-law", "", 3},
		// ISO-8859-1.
		{"folha-latin1.xml", "", "", "", 3},
		// Byte order mark, "Z" zone.
		{"who-bom.xml", "", "https://www.who.int/", "", 2},
	}
	for _, c := range cases {
		items, err := parseFeed(readFixture(t, c.file))
		if err != nil {
			t.Errorf("%s: %v", c.file, err)
			continue
		}
		if len(items) != c.items {
			t.Errorf("%s: %d items, want %d", c.file, len(items), c.items)
			continue
		}
		for _, it := range items {
			if it.Title == "" || !strings.HasPrefix(it.Link, "http") || it.Published.IsZero() {
				t.Errorf("%s: incomplete item %+v", c.file, it)
			}
			if strings.ContainsAny(it.Title+it.Summary, "<>") {
				t.Errorf("%s: markup left: %q / %q", c.file, it.Title, it.Summary)
			}
		}
		first := items[0]
		if c.title != "" && first.Title != c.title {
			t.Errorf("%s: title %q", c.file, first.Title)
		}
		if c.link != "" && !strings.HasPrefix(first.Link, c.link) {
			t.Errorf("%s: link %q", c.file, first.Link)
		}
		if c.summary != "" && !strings.HasPrefix(first.Summary, c.summary) {
			t.Errorf("%s: summary %q", c.file, first.Summary)
		}
	}
	items, _ := parseFeed(readFixture(t, "folha-latin1.xml"))
	if !strings.Contains(items[0].Title, "destrói") {
		t.Errorf("latin1 not decoded: %q", items[0].Title)
	}
	items, _ = parseFeed(readFixture(t, "dw-rdf.xml"))
	if want := time.Date(2026, 12, 18, 11, 19, 0, 0, time.UTC); !items[0].Published.Equal(want) {
		t.Errorf("dc:date: %v", items[0].Published)
	}
	if _, err := parseFeed([]byte("<html><body>Access denied</body></html>")); err == nil {
		t.Error("an HTML page parsed as a feed")
	}
}

// feedServer serves fixtures with an ETag, gzip when asked by the test, and
// 500 for /broken.
type feedServer struct {
	mu   sync.Mutex
	hits map[string]int
	t    *testing.T
}

func (s *feedServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.hits[r.URL.Path]++
	s.mu.Unlock()
	if r.URL.Path == "/broken" {
		http.Error(w, "boom", http.StatusInternalServerError)
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/")
	gz := strings.HasSuffix(name, ".gz")
	body, err := os.ReadFile("testdata/" + strings.TrimSuffix(name, ".gz"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	etag := `"v1"`
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("ETag", etag)
	if gz { // gzip sent without being asked, as some servers do
		var buf bytes.Buffer
		zw := gzip.NewWriter(&buf)
		zw.Write(body)
		zw.Close()
		body = buf.Bytes()
	}
	w.Write(body)
}

func TestRSSFetch(t *testing.T) {
	s := &feedServer{hits: map[string]int{}, t: t}
	srv := httptest.NewServer(s)
	defer srv.Close()
	feeds := []Feed{
		{URL: srv.URL + "/nyt-world.xml", Name: "NYT", Country: "US", Lang: "en", Topics: []string{"geopolitics"}},
		{URL: srv.URL + "/lemonde.xml.gz", Name: "Le Monde", Country: "FR", Lang: "fr"},
		{URL: srv.URL + "/who-bom.xml", Name: "WHO", Lang: "en"}, // only old items
		{URL: srv.URL + "/broken", Name: "Broken"},
	}
	src := NewRSS(feeds, WithVersion("test"), clock())
	arts, err := src.Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(arts) != 9 {
		t.Fatalf("got %d articles, want 9", len(arts))
	}
	for _, a := range arts {
		if a.Origin != "rss" || a.Fetched != fixedNow || len([]rune(a.Summary)) > summaryLen+1 {
			t.Errorf("bad article %+v", a)
		}
	}
	nyt := arts[0]
	if nyt.Source != "nytimes.com" || nyt.Country != "US" || nyt.Lang != "en" || !slices.Equal(nyt.Topics, []string{"geopolitics"}) {
		t.Errorf("nyt article: %+v", nyt)
	}
	if lm := arts[5]; lm.Source != "lemonde.fr" || lm.Lang != "fr" {
		t.Errorf("le monde article: %+v", lm)
	}

	// Second fetch: everything answers 304.
	arts, err = src.Fetch(context.Background())
	if err != nil || len(arts) != 0 {
		t.Fatalf("second fetch: %d articles, err %v", len(arts), err)
	}

	// Every feed failing is an error.
	bad := NewRSS([]Feed{{URL: srv.URL + "/broken"}}, clock())
	if _, err := bad.Fetch(context.Background()); err == nil {
		t.Error("no error when every feed fails")
	}
}

func TestHNFetch(t *testing.T) {
	var mu sync.Mutex
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits++
		mu.Unlock()
		http.ServeFile(w, r, "testdata/hn"+strings.TrimPrefix(r.URL.Path, "/item"))
	}))
	defer srv.Close()
	src := NewHN(WithBaseURL(srv.URL), clock())
	arts, err := src.Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(arts) != 5 { // 4 stories and an Ask HN; the dead story and the job are dropped
		t.Fatalf("got %d articles, want 5", len(arts))
	}
	first := arts[0]
	if first.URL != "https://meet.hn/" || first.Summary != "464 points, 149 comments on Hacker News" || first.Origin != "hn" ||
		first.Source != "news.ycombinator.com" || !slices.Equal(first.Topics, []string{"tech"}) {
		t.Errorf("first: %+v", first)
	}
	if ask := arts[4]; ask.URL != "https://news.ycombinator.com/item?id=101" {
		t.Errorf("ask HN url %q", ask.URL)
	}
	mu.Lock()
	before := hits
	mu.Unlock()
	arts, err = src.Fetch(context.Background())
	if err != nil || len(arts) != 0 {
		t.Fatalf("second fetch: %d, %v", len(arts), err)
	}
	if hits != before+1 {
		t.Errorf("items fetched again: %d requests", hits-before)
	}
}

func TestArxivFetch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := "testdata/arxiv-" + strings.TrimPrefix(r.URL.Path, "/") + ".xml"
		if _, err := os.Stat(name); err != nil {
			http.NotFound(w, r)
			return
		}
		http.ServeFile(w, r, name)
	}))
	defer srv.Close()
	src := NewArxiv(WithBaseURL(srv.URL), clock())
	arts, err := src.Fetch(context.Background())
	if err != nil {
		t.Fatal(err) // cs.LG is missing: logged, not fatal
	}
	// cs.AI: 2 new + 2 cross (replacements dropped); cs.CL repeats one of them.
	if len(arts) != 4 {
		t.Fatalf("got %d articles, want 4", len(arts))
	}
	for _, a := range arts {
		if a.Origin != "arxiv" || a.Source != "arxiv.org" || !slices.Equal(a.Topics, []string{"ai", "science"}) {
			t.Errorf("bad article %+v", a)
		}
		if strings.HasPrefix(a.Summary, "arXiv:") || strings.Contains(a.Summary, "Announce Type") {
			t.Errorf("summary head kept: %q", a.Summary[:60])
		}
	}
}

func TestDefaultFeeds(t *testing.T) {
	topics := map[string]bool{}
	for _, tp := range model.Topics {
		topics[tp] = true
	}
	urls := map[string]bool{}
	feeds := DefaultFeeds()
	if len(feeds) < 40 {
		t.Errorf("only %d feeds", len(feeds))
	}
	for _, f := range feeds {
		if urls[f.URL] {
			t.Errorf("duplicate feed %s", f.URL)
		}
		urls[f.URL] = true
		if f.Name == "" || !strings.HasPrefix(f.URL, "https://") || len(f.Lang) != 2 || (f.Country != "" && len(f.Country) != 2) {
			t.Errorf("bad feed %+v", f)
		}
		for _, tp := range f.Topics {
			if !topics[tp] {
				t.Errorf("%s: unknown topic %q", f.Name, tp)
			}
		}
	}
}

func TestDefaults(t *testing.T) {
	names := map[string]bool{}
	for _, s := range Defaults("1.0.0") {
		if names[s.Name()] || s.Interval() <= 0 {
			t.Errorf("source %q", s.Name())
		}
		names[s.Name()] = true
	}
	for _, n := range []string{"gdelt", "rss", "hn", "arxiv"} {
		if !names[n] {
			t.Errorf("missing source %q", n)
		}
	}
}
