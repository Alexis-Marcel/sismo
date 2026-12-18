package source

import (
	"archive/zip"
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

var fixedNow = time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)

func clock() Option { return withClock(func() time.Time { return fixedNow }) }

func zipFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create(strings.TrimSuffix(name, ".csv") + ".csv")
	if err != nil {
		t.Fatal(err)
	}
	w.Write(data)
	zw.Close()
	return buf.Bytes()
}

func TestParseGKGEnglish(t *testing.T) {
	f, err := os.Open("testdata/gkg-en.csv")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	arts, err := parseGKG(f, false, fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	if len(arts) != 30 {
		t.Fatalf("got %d articles, want 30", len(arts))
	}
	isoCodes := map[string]bool{}
	for _, c := range fipsToISO {
		isoCodes[c] = true
	}
	var ghana bool
	for _, a := range arts {
		if a.Origin != "gdelt" || a.Lang != "en" || a.Source == "" || !strings.HasPrefix(a.URL, "http") {
			t.Errorf("bad article %+v", a)
		}
		if strings.Contains(a.Title, "&#x") {
			t.Errorf("title not unescaped: %q", a.Title)
		}
		if !a.Published.Equal(time.Date(2026, 12, 18, 10, 45, 0, 0, time.UTC)) {
			t.Errorf("published %v", a.Published)
		}
		for _, p := range a.Places {
			if !isoCodes[p] {
				t.Errorf("place %q is not a mapped ISO code", p)
			}
		}
		if a.Source == "ghanamma.com" {
			ghana = true
			if a.Title != "Sunyanimanhene outlines 10-year development agenda" || a.Country != "GH" {
				t.Errorf("ghanamma article: %q %q", a.Title, a.Country)
			}
		}
		if a.Source == "geographical.co.uk" && (len(a.Places) == 0 || a.Places[0] != "GB" || a.Country != "GB") {
			t.Errorf("geographical.co.uk: places %v, country %q", a.Places, a.Country)
		}
		if a.Source == "koreatimes.co.kr" && a.Country != "KR" {
			t.Errorf("koreatimes country %q", a.Country)
		}
	}
	if !ghana {
		t.Error("ghanamma.com row missing")
	}
	if got := arts[0]; got.Source != "kbs.co.kr" || got.Country != "KR" || got.URL != "https://world.kbs.co.kr/service/news_view.htm?lang=e&Seq_Code=206285" {
		t.Errorf("first article: %+v", got)
	}
}

func TestParseGKGTranslation(t *testing.T) {
	f, err := os.Open("testdata/gkg-translation.csv")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	arts, err := parseGKG(f, true, fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	if len(arts) != 29 { // one row has an empty title
		t.Fatalf("got %d articles, want 29", len(arts))
	}
	want := map[string]string{"fnnews.com": "ko", "wiadomosci.wp.pl": "pl", "boursorama.com": "fr", "noz.de": "de", "globo.com": "pt"}
	for _, a := range arts {
		if a.Lang == "" {
			t.Errorf("no language: %+v", a)
		}
		if l, ok := want[a.Source]; ok && a.Lang != l {
			t.Errorf("%s: lang %q, want %q", a.Source, a.Lang, l)
		}
	}
	if arts[0].Source != "fnnews.com" || !strings.ContainsRune(arts[0].Title, '대') {
		t.Errorf("Korean title not decoded: %q", arts[0].Title)
	}
}

// gdeltServer serves lastupdate files naming slot latest and the files of
// the slots in avail; it counts the requests per path.
type gdeltServer struct {
	mu     sync.Mutex
	latest string
	avail  map[string][]byte
	hits   map[string]int
}

func (s *gdeltServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hits[r.URL.Path]++
	if r.Header.Get("User-Agent") != "sismo/test" {
		http.Error(w, "no user agent", http.StatusForbidden)
		return
	}
	switch r.URL.Path {
	case "/lastupdate.txt":
		w.Write([]byte("75748 x http://data.example.org/gdeltv2/" + s.latest + ".export.CSV.zip\n3768190 x http://data.example.org/gdeltv2/" + s.latest + ".gkg.csv.zip\n"))
		return
	case "/lastupdate-translation.txt":
		w.Write([]byte("13748375 x http://data.example.org/gdeltv2/" + s.latest + ".translation.gkg.csv.zip\n"))
		return
	}
	if b, ok := s.avail[strings.TrimPrefix(r.URL.Path, "/")]; ok {
		w.Write(b)
		return
	}
	http.NotFound(w, r)
}

func TestGDELTFetch(t *testing.T) {
	en, tr := zipFixture(t, "gkg-en.csv"), zipFixture(t, "gkg-translation.csv")
	s := &gdeltServer{
		latest: "20261218111500", // 11:15 and 11:00 are listed but not out yet
		avail: map[string][]byte{
			"20261218104500.gkg.csv.zip":             en,
			"20261218104500.translation.gkg.csv.zip": tr,
		},
		hits: map[string]int{},
	}
	srv := httptest.NewServer(s)
	defer srv.Close()
	g := NewGDELT(WithBaseURL(srv.URL), WithVersion("test"), clock())
	ctx := context.Background()

	arts, err := g.Fetch(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(arts) != 59 {
		t.Fatalf("first fetch: %d articles, want 59", len(arts))
	}
	if s.hits["/20261218111500.gkg.csv.zip"] != 1 || s.hits["/20261218110000.gkg.csv.zip"] != 1 || s.hits["/20261218103000.gkg.csv.zip"] != 0 {
		t.Errorf("walk back: %v", s.hits)
	}

	// Nothing new: the done slot is not read again.
	arts, err = g.Fetch(ctx)
	if err != nil || len(arts) != 0 {
		t.Fatalf("second fetch: %d articles, err %v", len(arts), err)
	}
	if s.hits["/20261218104500.gkg.csv.zip"] != 1 {
		t.Errorf("slot read twice: %v", s.hits)
	}
	if s.hits["/20261218111500.gkg.csv.zip"] != 1 {
		t.Errorf("went past the first missing slot: %v", s.hits)
	}

	// 11:00 comes out: it is read, then 11:15 is tried again.
	s.mu.Lock()
	s.avail["20261218110000.gkg.csv.zip"] = en
	s.mu.Unlock()
	arts, err = g.Fetch(ctx)
	if err != nil || len(arts) != 30 {
		t.Fatalf("third fetch: %d articles, err %v", len(arts), err)
	}
	if s.hits["/20261218111500.gkg.csv.zip"] != 2 {
		t.Errorf("next slot not tried: %v", s.hits)
	}
}

func TestGDELTSkipsLostSlot(t *testing.T) {
	en := zipFixture(t, "gkg-en.csv")
	s := &gdeltServer{latest: "20261218104500", avail: map[string][]byte{"20261218104500.gkg.csv.zip": en}, hits: map[string]int{}}
	srv := httptest.NewServer(s)
	defer srv.Close()
	g := NewGDELT(WithBaseURL(srv.URL), WithVersion("test"), clock())
	if _, err := g.Fetch(context.Background()); err != nil {
		t.Fatal(err)
	}
	// Four hours later, 11:00 never came out but 11:15 onwards did.
	s.mu.Lock()
	s.latest = "20261218150000"
	s.avail["20261218111500.gkg.csv.zip"] = en
	s.mu.Unlock()
	arts, err := g.Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(arts) != 30 || s.hits["/20261218111500.gkg.csv.zip"] != 1 {
		t.Errorf("lost slot not skipped: %d articles, %v", len(arts), s.hits)
	}
}

func TestJunkTitle(t *testing.T) {
	for _, c := range []struct {
		title, dom string
		junk       bool
	}{
		{"Χαμός - ΤΑ ΝΕΑ", "tanea.gr", true},
		{"Respublika - Naujienų ir žinių portalas", "respublika.lt", true},
		{"Ελλάδα", "example.org", true},
		{"Example", "example.org", true},
		{"热点", "example.org", true},
		{"Ukraine strikes Crimean Bridge again, Russian authorities say", "example.org", false},
		{"Darko Lazić o Bariču", "example.org", false},
		{"Ukraine - Russia talks resume in Geneva", "example.org", false},
		{"会宁震区板房加速搭建 物资运输优先保障", "example.org", false},
		{"Brexit: what changes on January 1", "example.org", false},
		{"Example | Fim de semana tem shows, teatro e novos filmes", "example.org", false},
		{"精选 | 夜盘盘前要闻汇总 12月18日 周五", "example.org", false},
	} {
		if got := junkTitle(c.title, c.dom); got != c.junk {
			t.Errorf("junkTitle(%q, %q) = %v, want %v", c.title, c.dom, got, c.junk)
		}
	}
}
